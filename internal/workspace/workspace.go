// Package workspace gives each task a folder: a git worktree when the task names a repo, an empty folder otherwise.
package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/safegit"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// Workspaces creates and removes task folders under one factory folder.
type Workspaces struct {
	home   string
	prefix string
	git    *safegit.Runner
	// log receives warnings, such as a local repo whose tasks start from HEAD. It is nil until SetLog, and sfy then logs nothing.
	log io.Writer
}

// SetLog sends warnings to w. Call it before the first Prepare.
func (w *Workspaces) SetLog(log io.Writer) { w.log = log }

// New returns Workspaces that keep task folders in home/work and clones in home/repos.
func New(home string) *Workspaces {
	return NewPrefixed(home, "")
}

// NewPrefixed returns Workspaces whose legacy task branches carry prefix after sfy/, as in sfy/<prefix>t1.
// It reads the operator's git login settings once, so a change applies at the next start of sfy.
func NewPrefixed(home, prefix string) *Workspaces {
	return &Workspaces{home: home, prefix: prefix, git: safegit.New(home)}
}

func (w *Workspaces) dir(id string) string {
	return filepath.Join(w.home, "work", id)
}

// Prepare fixes the branch and lease of a task, makes its folder unless t.Dir is set, and returns both even on an error.
// At the first start of a task with a repo, it also records the push URL of origin. It never replaces a recorded URL.
// It runs git and may block up to the git timeout, and a reopened task keeps a folder or branch that holds its work.
func (w *Workspaces) Prepare(t task.Task) (task.Prepared, error) {
	p := task.Prepared{Dir: t.Dir, Branch: t.Branch, Lease: t.Lease, PushURL: t.PushURL}
	if err := w.fixBranchAndURL(t, &p); err != nil || p.Dir != "" {
		return p, err
	}
	t.Branch, t.Lease = p.Branch, p.Lease
	dir, err := w.create(t, t.Reopened)
	if err != nil {
		return p, fmt.Errorf("create workspace: %w", err)
	}
	p.Dir = dir
	return p, nil
}

// fixBranchAndURL records the branch and lease of a task with a repo in p.
// Unless p.Dir is set, it also records the push URL of origin at the first start, and never replaces a recorded URL.
func (w *Workspaces) fixBranchAndURL(t task.Task, p *task.Prepared) error {
	if t.Repo != "" {
		if err := w.chooseBranch(t, p); err != nil {
			return fmt.Errorf("choose branch: %w", err)
		}
	}
	if p.Dir != "" {
		return nil
	}
	// Agents of a reopened task ran before, and they may have changed the repo's config. The lead confirms its URL instead.
	if t.Repo != "" && p.PushURL == "" && !t.Reopened {
		url, err := w.originPushURL(t.Repo)
		if err != nil {
			return fmt.Errorf("record push URL: %w", err)
		}
		p.PushURL = url
	}
	return nil
}

// Reserve fixes the branch, lease and push URL of a task as Prepare does, and creates a new branch but no folder.
// It returns p even on an error, such as *BranchBusyError for a checked out branch or *BranchHasWorkError for unpushed commits.
func (w *Workspaces) Reserve(t task.Task) (task.Prepared, error) {
	p := task.Prepared{Branch: t.Branch, Lease: t.Lease, PushURL: t.PushURL}
	if t.Repo == "" {
		return p, errors.New("reserve a branch: the task has no repo")
	}
	if err := w.fixBranchAndURL(t, &p); err != nil {
		return p, err
	}
	repo, base, err := w.source(t.Repo)
	if err != nil {
		return p, err
	}
	if err := w.requireFree(repo, p.Branch); err != nil {
		return p, err
	}
	baseCommit, err := w.git.Shared(repo, safegit.Offline, "rev-parse", "--verify", base+"^{commit}")
	if err != nil {
		return p, err
	}
	tip, err := branchTip(w.git, repo, p.Branch)
	if err != nil {
		return p, err
	}
	switch {
	case tip != "":
		return p, w.requireNoLocalWork(t, p, repo, baseCommit)
	case t.Existing == "":
		_, err = w.git.Shared(repo, safegit.Offline, "branch", "--no-track", p.Branch, baseCommit)
	}
	return p, err
}

// requireNoLocalWork fails with *BranchHasWorkError when the local task branch has commits that neither base nor the branch at the push URL holds.
// It fetches that branch only when the URL has it.
func (w *Workspaces) requireNoLocalWork(t task.Task, p task.Prepared, repo safegit.Repo, base string) error {
	t.Branch = p.Branch
	remoteTip, err := w.ConfirmRemote(t, p.PushURL)
	if err != nil {
		return err
	}
	if remoteTip == "" {
		return w.requireHeld(repo, p.Branch, base)
	}
	if err := w.fetchFrom(repo, p.PushURL, p.Branch); err != nil {
		return err
	}
	return w.requireHeld(repo, p.Branch, base, remoteTip)
}

// FetchBranch moves the local task branch to the commit sha, which it fetches from the task's push URL.
// It fails with *BranchBusyError for a checked out branch, and with *BranchHasWorkError when a local commit is in neither sha nor the base.
// A branch whose tip is replace moves without that check, and an empty replace names no tip.
func (w *Workspaces) FetchBranch(t task.Task, sha, replace string) error {
	repo, base, err := w.source(t.Repo)
	if err != nil {
		return err
	}
	if err := w.requireFree(repo, t.Branch); err != nil {
		return err
	}
	if err := w.fetchFrom(repo, t.PushURL, t.Branch); err != nil {
		return err
	}
	tip, err := branchTip(w.git, repo, t.Branch)
	if err != nil {
		return err
	}
	if tip != "" && tip != replace {
		if err := w.requireHeld(repo, t.Branch, base, sha); err != nil {
			return err
		}
	}
	return w.setRef(repo, t.Branch, sha, tip)
}

// setRef moves branch from the commit old to sha. An empty old creates the branch.
func (w *Workspaces) setRef(repo safegit.Repo, branch, sha, old string) error {
	// The old value makes git refuse the move when the branch changed after the check.
	_, err := w.git.Shared(repo, safegit.Offline, "update-ref", "refs/heads/"+branch, sha, old)
	return err
}

// AdvanceBranch moves the local task branch to sha, only when sha from the task's push URL holds the whole branch.
// It fails without a local task branch, because no commit then shows what the pushed branch must hold.
// It fails with *BranchBusyError for a checked out branch.
func (w *Workspaces) AdvanceBranch(t task.Task, sha string) error {
	repo, err := safegit.Find(w.RepoFolder(t.Repo))
	if err != nil {
		return err
	}
	tip, err := branchTip(w.git, repo, t.Branch)
	if err != nil {
		return err
	}
	if tip == "" {
		return fmt.Errorf("the repo has no local branch %s", t.Branch)
	}
	if err := w.requireFree(repo, t.Branch); err != nil {
		return err
	}
	if err := w.fetchFrom(repo, t.PushURL, t.Branch); err != nil {
		return err
	}
	if err := w.requireHeld(repo, t.Branch, sha); err != nil {
		return fmt.Errorf("the branch on the push URL lacks a commit of the local branch: %w", err)
	}
	return w.setRef(repo, t.Branch, sha, tip)
}

// requireFree fails with *BranchBusyError when a worktree holds branch. A folder that someone deleted by hand does not count.
func (w *Workspaces) requireFree(repo safegit.Repo, branch string) error {
	if _, err := w.git.Shared(repo, safegit.Offline, "worktree", "prune"); err != nil {
		return err
	}
	holder, err := worktreeHolding(w.git, repo, branch)
	if err != nil {
		return err
	}
	if holder != "" {
		return &BranchBusyError{Branch: branch, Worktree: holder}
	}
	return nil
}

// fetchFrom fetches the objects of branch from url. It moves no ref of the repo.
func (w *Workspaces) fetchFrom(repo safegit.Repo, url, branch string) error {
	network := safegit.Remote
	if safegit.LocalURL(url) {
		network = safegit.LocalRemote
	}
	_, err := w.git.Shared(repo, network, "fetch", "--no-tags", "--", url, "refs/heads/"+branch)
	return err
}

// requireHeld fails with *BranchHasWorkError when the local branch has a commit that none of holders reaches.
func (w *Workspaces) requireHeld(repo safegit.Repo, branch string, holders ...string) error {
	args := []string{"rev-list", "--count", "refs/heads/" + branch}
	for _, holder := range holders {
		args = append(args, "^"+holder)
	}
	ahead, err := w.git.Shared(repo, safegit.Offline, args...)
	if err != nil {
		return err
	}
	if ahead != "0" {
		return &BranchHasWorkError{Branch: branch}
	}
	return nil
}

// chooseBranch fixes the branch of a task with a repo in p.
func (w *Workspaces) chooseBranch(t task.Task, p *task.Prepared) error {
	if t.Existing != "" {
		p.Branch = t.Existing
		if p.Lease != "" {
			return nil
		}
		// The checkout records the remote sha, which later pushes must still find on the remote.
		sha, err := w.RemoteBranch(t)
		p.Lease = sha
		return err
	}
	if p.Branch = w.BranchOf(t); p.Branch != "" {
		return nil
	}
	branch, err := w.newBranch(t)
	p.Branch = branch
	return err
}

// BranchOf returns the task's branch. A task with a repo that started before tasks carried a branch keeps its old name.
// It returns "" for a task with no repo and for a task that has not started and has no branch yet.
func (w *Workspaces) BranchOf(t task.Task) string {
	if t.Branch == "" && t.Repo != "" && (t.Dir != "" || t.Reopened) {
		return w.legacyBranch(t.ID)
	}
	return t.Branch
}

// create makes the folder of a task on t.Branch. With restore, a branch that holds work is checked out as it is.
func (w *Workspaces) create(t task.Task, restore bool) (dir string, err error) {
	dir = w.dir(t.ID)
	if restore && w.holdsTask(t) {
		return dir, nil
	}
	if err := requireEmpty(dir); err != nil {
		return "", err
	}
	if t.Repo == "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", fmt.Errorf("create folder %s: %w", dir, err)
		}
		return dir, nil
	}
	add, err := w.worktreeAdder(t, dir, restore)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return "", fmt.Errorf("create folder %s: %w", filepath.Dir(dir), err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
		return "", fmt.Errorf("create folder %s: %w", dir, err)
	}
	if err := add(); err != nil {
		if rmErr := os.Remove(dir); rmErr != nil && !os.IsNotExist(rmErr) {
			return "", fmt.Errorf("%w (and the folder stays: %v)", err, rmErr)
		}
		return "", err
	}
	return dir, nil
}

// worktreeAdder finds the task's repository and returns the call that checks out the task's branch in dir.
// A Branch section's branch comes from origin, so only a new branch needs the base that source picks.
func (w *Workspaces) worktreeAdder(t task.Task, dir string, restore bool) (func() error, error) {
	if t.Existing != "" {
		repo, err := w.repository(t.Repo)
		if err != nil {
			return nil, err
		}
		return func() error { return addExistingWorktree(w.git, repo, dir, t.Existing, restore) }, nil
	}
	repo, base, err := w.source(t.Repo)
	if err != nil {
		return nil, err
	}
	return func() error { return addWorktree(w.git, repo, dir, t.Branch, base, restore) }, nil
}

// legacyBranch returns the branch name from before tasks carried their own: sfy/<prefix><id>.
func (w *Workspaces) legacyBranch(id string) string { return "sfy/" + w.prefix + id }

// newBranch returns the first free name of the form <type>/<slug>, <type>/<slug>-2, <type>/<slug>-3 and so on.
// A name is taken when the repo has a local branch of that name or any remote has one.
// It fetches no branch and creates none.
func (w *Workspaces) newBranch(t task.Task) (string, error) {
	repo, err := w.repository(t.Repo)
	if err != nil {
		return "", err
	}
	remotes, err := w.git.Shared(repo, safegit.Offline, "remote")
	if err != nil {
		return "", err
	}
	base := t.BranchBase()
	for n := 1; ; n++ {
		name := base
		if n > 1 {
			name = fmt.Sprintf("%s-%d", base, n)
		}
		taken, err := branchTaken(w.git, repo, strings.Fields(remotes), name)
		if err != nil || !taken {
			return name, err
		}
	}
}

// branchTaken reports whether the repo or one of its remotes has a branch with this name.
func branchTaken(g *safegit.Runner, repo safegit.Repo, remotes []string, name string) (bool, error) {
	if _, err := g.Shared(repo, safegit.Offline, "rev-parse", "--verify", "--quiet", "refs/heads/"+name); err == nil {
		return true, nil
	}
	for _, remote := range remotes {
		out, err := fromRemote(g, repo, remote, "ls-remote", "--heads", remote, "refs/heads/"+name)
		if err != nil {
			return false, err
		}
		if out != "" {
			return true, nil
		}
	}
	return false, nil
}

// holdsTask reports whether the task's folder still holds its work: its worktree on the task branch, or a plain folder with files.
// It reads the HEAD file of the worktree's git folder, after Worktree checked that the folder belongs to the task's repo.
func (w *Workspaces) holdsTask(t task.Task) bool {
	dir := w.dir(t.ID)
	if t.Repo == "" {
		entries, err := os.ReadDir(dir)
		return err == nil && len(entries) > 0
	}
	repo, err := safegit.Find(w.RepoFolder(t.Repo))
	if err != nil {
		return false
	}
	gitDir, err := repo.Worktree(dir)
	if err != nil {
		return false
	}
	head, err := safegit.Head(gitDir)
	return err == nil && head == "ref: refs/heads/"+w.BranchOf(t)
}

// addWorktree checks out branch in dir. A leftover branch that holds no work of its own moves to base.
// With keep, the branch stays as it is, whatever work it holds.
func addWorktree(g *safegit.Runner, repo safegit.Repo, dir, branch, base string, keep bool) error {
	// A task folder that someone deleted by hand must stop holding its branch.
	if _, err := g.Shared(repo, safegit.Offline, "worktree", "prune"); err != nil {
		return err
	}
	baseCommit, err := g.Shared(repo, safegit.Offline, "rev-parse", "--verify", base+"^{commit}")
	if err != nil {
		return err
	}
	return checkOutBranch(g, repo, dir, branch, baseCommit, keep)
}

// checkOutBranch checks out branch in dir, and creates it at start with no upstream when the repo lacks it.
// A leftover branch moves to start as resetLeftover says.
func checkOutBranch(g *safegit.Runner, repo safegit.Repo, dir, branch, start string, keep bool) error {
	if _, err := g.Shared(repo, safegit.Offline, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); err != nil {
		_, err := g.Shared(repo, safegit.Offline, "worktree", "add", "--no-track", "-b", branch, dir, start)
		return err
	}
	if err := resetLeftover(g, repo, branch, start, keep); err != nil {
		return err
	}
	_, err := g.Shared(repo, safegit.Offline, "worktree", "add", dir, branch)
	return err
}

// resetLeftover moves a leftover branch to start, and fails when another worktree holds it or it has commits that start lacks.
// With keep, the branch stays where it is, but another worktree must still not hold it.
func resetLeftover(g *safegit.Runner, repo safegit.Repo, branch, start string, keep bool) error {
	holder, err := worktreeHolding(g, repo, branch)
	if err != nil {
		return err
	}
	if holder != "" {
		return &BranchBusyError{Branch: branch, Worktree: holder}
	}
	if keep {
		return nil
	}
	ahead, err := g.Shared(repo, safegit.Offline, "rev-list", "--count", start+"..refs/heads/"+branch)
	if err != nil {
		return err
	}
	if ahead != "0" {
		return &BranchHasWorkError{Branch: branch}
	}
	// Without --no-track, git writes an upstream to .git/config when start is a remote branch.
	_, err = g.Shared(repo, safegit.Offline, "branch", "--no-track", "-f", branch, start)
	return err
}

// addExistingWorktree checks out a local branch of the name branch in dir, at origin/<branch> and with no upstream.
// An upstream is a write to .git/config, which git refuses while .git/config.lock exists, as it does under some sandboxes.
// A leftover local branch that holds no work beyond origin/<branch> moves to it. With keep, a leftover branch stays as it is.
func addExistingWorktree(g *safegit.Runner, repo safegit.Repo, dir, branch string, keep bool) error {
	if _, err := g.Shared(repo, safegit.Offline, "worktree", "prune"); err != nil {
		return err
	}
	remoteRef := "refs/remotes/origin/" + branch
	if _, err := fromRemote(g, repo, "origin", "fetch", "origin", "+refs/heads/"+branch+":"+remoteRef); err != nil {
		return err
	}
	return checkOutBranch(g, repo, dir, branch, remoteRef, keep)
}

// fromRemote runs a git call that reads from remote. It may read a local path only when the remote's fetch URL is one.
func fromRemote(g *safegit.Runner, repo safegit.Repo, remote string, args ...string) (string, error) {
	url, err := g.Shared(repo, safegit.Offline, "remote", "get-url", remote)
	if err != nil {
		return "", err
	}
	n := safegit.Remote
	if safegit.LocalURL(url) {
		n = safegit.LocalRemote
	}
	return g.Shared(repo, n, args...)
}

// BranchError reports a Branch section that sfy refuses.
type BranchError struct {
	Branch, Reason string
}

func (e *BranchError) Error() string {
	return "## Branch " + e.Branch + ": " + e.Reason
}

// RemoteBranch checks the task's Branch section and returns the sha that the branch has on origin.
// It refuses a repo with no origin, a branch that origin lacks, and the default branch.
// The default branch is the one that origin's HEAD names, or the branch that a local repo folder has checked out.
func (w *Workspaces) RemoteBranch(t task.Task) (string, error) {
	repo, err := w.repository(t.Repo)
	if err != nil {
		return "", err
	}
	branch := t.Existing
	if remotes, err := w.git.Shared(repo, safegit.Offline, "remote"); err != nil {
		return "", err
	} else if !slices.Contains(strings.Fields(remotes), "origin") {
		return "", &BranchError{Branch: branch, Reason: "the repo has no remote named origin"}
	}
	out, err := fromRemote(w.git, repo, "origin", "ls-remote", "--symref", "origin", "HEAD", "refs/heads/"+branch)
	if err != nil {
		return "", err
	}
	sha, def := parseLsRemote(out, branch)
	if sha == "" {
		return "", &BranchError{Branch: branch, Reason: "the remote has no such branch"}
	}
	if _, ok := localRepo(t.Repo); ok {
		if current, err := w.git.Shared(repo, safegit.Offline, "symbolic-ref", "--short", "HEAD"); err == nil && current == branch {
			def = branch
		}
	}
	if def == branch {
		return "", &BranchError{Branch: branch, Reason: "this is the default branch, which a task never pushes to"}
	}
	return sha, nil
}

// parseLsRemote reads the output of git ls-remote --symref for HEAD and one branch.
// It returns the sha of the branch and the name of the branch that HEAD names, each empty when absent.
func parseLsRemote(out, branch string) (sha, def string) {
	for _, line := range strings.Split(out, "\n") {
		if ref, ok := strings.CutPrefix(line, "ref: refs/heads/"); ok {
			def, _, _ = strings.Cut(ref, "\t")
			continue
		}
		if id, name, ok := strings.Cut(line, "\t"); ok && name == "refs/heads/"+branch {
			sha = id
		}
	}
	return sha, def
}

// worktreeHolding returns the path of the worktree that has branch checked out, or "".
func worktreeHolding(g *safegit.Runner, repo safegit.Repo, branch string) (string, error) {
	out, err := g.Shared(repo, safegit.Offline, "worktree", "list", "--porcelain")
	if err != nil {
		return "", err
	}
	var path string
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			path = strings.TrimPrefix(line, "worktree ")
		case line == "branch refs/heads/"+branch:
			return path, nil
		}
	}
	return "", nil
}

// NotEmptyError reports a task folder that already holds files.
type NotEmptyError struct {
	Dir string
}

func (e *NotEmptyError) Error() string {
	return "folder " + e.Dir + " already exists and is not empty"
}

// BranchBusyError reports a task branch that another worktree has checked out.
type BranchBusyError struct {
	Branch, Worktree string
}

func (e *BranchBusyError) Error() string {
	return "branch " + e.Branch + " is checked out in worktree " + e.Worktree
}

// BranchHasWorkError reports a task branch with commits that the base lacks.
type BranchHasWorkError struct {
	Branch string
}

func (e *BranchHasWorkError) Error() string {
	return "branch " + e.Branch + " holds work that sfy will not overwrite"
}

// CloneInUseError reports a broken clone that a task folder still uses, so sfy keeps it.
type CloneInUseError struct {
	Clone string
}

func (e *CloneInUseError) Error() string {
	return "clone " + e.Clone + " is broken but a task folder uses it"
}

// requireEmpty fails when dir exists and holds anything.
func requireEmpty(dir string) error {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read folder %s: %w", dir, err)
	}
	if len(entries) > 0 {
		return &NotEmptyError{Dir: dir}
	}
	return nil
}

// source returns the repository to add a worktree to and the base to start from.
// The base is origin's default branch after a fetch, so commits that only a local repo holds do not reach the task.
// A local repo without origin, or whose fetch fails, starts from its current HEAD, and the log gets a warning.
func (w *Workspaces) source(repo string) (found safegit.Repo, base string, err error) {
	found, err = w.repository(repo)
	if err != nil {
		return safegit.Repo{}, "", err
	}
	if _, ok := localRepo(repo); !ok {
		return found, "refs/remotes/origin/HEAD", nil
	}
	base, err = remoteDefault(w.git, found)
	if err != nil {
		w.logf("warning: tasks of %s start from HEAD: %q", repo, err.Error())
		return found, "HEAD", nil
	}
	return found, base, nil
}

// repository returns the repo of a Repo section: a local repo as it is, or the clone of a URL after a fetch.
func (w *Workspaces) repository(repo string) (safegit.Repo, error) {
	if local, ok := localRepo(repo); ok {
		return safegit.Find(local)
	}
	clone := filepath.Join(w.home, "repos", cloneName(repo))
	if found, ok := isClone(w.git, clone); ok {
		if _, err := fromRemote(w.git, found, "origin", "fetch", "origin"); err != nil {
			return safegit.Repo{}, err
		}
		return found, nil
	}
	if _, err := os.Lstat(clone); err == nil {
		if w.usesClone(clone) {
			return safegit.Repo{}, &CloneInUseError{Clone: clone}
		}
	}
	if err := os.RemoveAll(clone); err != nil {
		return safegit.Repo{}, fmt.Errorf("remove broken clone %s: %w", clone, err)
	}
	if err := cloneInto(w.git, repo, clone); err != nil {
		return safegit.Repo{}, err
	}
	return safegit.Find(clone)
}

// remoteDefault fetches origin in a local repo and returns origin's default branch as a full ref, such as refs/remotes/origin/main.
// A repo made with git init and git remote add has no origin/HEAD, so it asks origin which branch its HEAD names.
func remoteDefault(g *safegit.Runner, repo safegit.Repo) (string, error) {
	remotes, err := g.Shared(repo, safegit.Offline, "remote")
	if err != nil {
		return "", err
	}
	if !slices.Contains(strings.Fields(remotes), "origin") {
		return "", errors.New("the repo has no remote named origin")
	}
	if _, err := fromRemote(g, repo, "origin", "fetch", "origin"); err != nil {
		return "", err
	}
	if _, err := g.Shared(repo, safegit.Offline, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/HEAD"); err == nil {
		return "refs/remotes/origin/HEAD", nil
	}
	out, err := fromRemote(g, repo, "origin", "ls-remote", "--symref", "origin", "HEAD")
	if err != nil {
		return "", err
	}
	if _, def := parseLsRemote(out, ""); def != "" {
		return "refs/remotes/origin/" + def, nil
	}
	return "", errors.New("origin names no default branch")
}

func (w *Workspaces) logf(format string, args ...any) {
	if w.log != nil {
		_, _ = fmt.Fprintf(w.log, "%s %s\n", time.Now().Format(time.RFC3339), fmt.Sprintf(format, args...))
	}
}

// isClone returns the repo of dir and reports whether dir is the top folder of a git repository of its own that git can read.
func isClone(g *safegit.Runner, dir string) (safegit.Repo, bool) {
	repo, err := safegit.Find(dir)
	if err != nil {
		return safegit.Repo{}, false
	}
	if want, err := filepath.EvalSymlinks(dir); err != nil || repo.Root != want {
		return safegit.Repo{}, false
	}
	if _, err := g.Shared(repo, safegit.Offline, "rev-parse", "--git-dir"); err != nil {
		return safegit.Repo{}, false
	}
	return repo, true
}

// usesClone reports whether a task folder under home/work has its git data inside clone.
func (w *Workspaces) usesClone(clone string) bool {
	if resolved, err := filepath.EvalSymlinks(clone); err == nil {
		clone = resolved
	}
	entries, _ := os.ReadDir(filepath.Join(w.home, "work"))
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(w.home, "work", e.Name(), ".git"))
		if err != nil {
			continue
		}
		gitdir := strings.TrimSpace(strings.TrimPrefix(string(data), "gitdir:"))
		if strings.HasPrefix(gitdir, clone+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// cloneInto clones under a temporary name and renames it, so a killed clone never looks like a clone.
func cloneInto(g *safegit.Runner, repo, clone string) error {
	parent := filepath.Dir(clone)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return fmt.Errorf("create folder for clones: %w", err)
	}
	tmp, err := os.MkdirTemp(parent, ".clone-")
	if err != nil {
		return fmt.Errorf("create folder for clone: %w", err)
	}
	if err := g.Clone(repo, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	if err := os.Rename(tmp, clone); err != nil {
		_ = os.RemoveAll(tmp)
		return fmt.Errorf("move clone into place: %w", err)
	}
	return nil
}

// localRepo reports whether repo is an absolute path, after ~/ expansion, to an existing folder.
func localRepo(repo string) (string, bool) {
	if rest, ok := strings.CutPrefix(repo, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", false
		}
		repo = filepath.Join(home, rest)
	}
	if !filepath.IsAbs(repo) {
		return "", false
	}
	info, err := os.Stat(repo)
	return repo, err == nil && info.IsDir()
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// cloneName derives a folder name from a repo URL. The hash keeps two URLs with the same last part apart.
func cloneName(repo string) string {
	last := repo[strings.LastIndexAny(repo, "/:")+1:]
	last = strings.TrimSuffix(last, ".git")
	last = strings.Trim(unsafeName.ReplaceAllString(last, "-"), "-.")
	if last == "" {
		last = "repo"
	}
	sum := sha256.Sum256([]byte(repo))
	return last + "-" + hex.EncodeToString(sum[:])[:8]
}

// HoldsWork reports whether a task's workspace holds work that Remove would delete, such as files in a plain folder.
// A worktree holds work when it differs from the task branch, when that branch is gone, or when its git link is wrong.
func (w *Workspaces) HoldsWork(t task.Task) (bool, error) {
	dir := w.dir(t.ID)
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil || t.Repo == "" {
		return len(entries) > 0, err
	}
	repo, err := safegit.Find(w.RepoFolder(t.Repo))
	if err != nil {
		return false, err
	}
	tip, err := branchTip(w.git, repo, w.BranchOf(t))
	if err != nil || tip == "" {
		return tip == "", err
	}
	dirty, err := w.git.Status(repo, dir, tip)
	if gitErr := (*safegit.GitFileError)(nil); errors.As(err, &gitErr) {
		return true, nil
	}
	return dirty, err
}

// branchTip returns the sha of the local branch, or "" when the repo has no such branch.
func branchTip(g *safegit.Runner, repo safegit.Repo, branch string) (string, error) {
	ref := "refs/heads/" + branch
	out, err := g.Shared(repo, safegit.Offline, "for-each-ref", "--format=%(objectname) %(refname)", ref)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(out, "\n") {
		if sha, name, _ := strings.Cut(line, " "); name == ref {
			return sha, nil
		}
	}
	return "", nil
}

// HasRemote reports whether the task's repo has a remote. A repo that exists only locally has none.
func (w *Workspaces) HasRemote(t task.Task) (bool, error) {
	repo, err := safegit.Find(w.RepoFolder(t.Repo))
	if err != nil {
		return false, err
	}
	out, err := w.git.Shared(repo, safegit.Offline, "remote")
	if err != nil {
		return false, err
	}
	return out != "", nil
}

// RepoFolder returns the folder that a task's worktree belongs to: a local repo itself, or the clone of a URL.
// The clone folder is known before the clone exists.
func (w *Workspaces) RepoFolder(repo string) string {
	if local, ok := localRepo(repo); ok {
		return local
	}
	return filepath.Join(w.home, "repos", cloneName(repo))
}

// GitFolder returns the git folder of a task's worktree, or "" for a task with no repo.
// It reads files and runs no git, and a git link that does not lead into the task's repo gives a *safegit.GitFileError.
func (w *Workspaces) GitFolder(t task.Task) (string, error) {
	if t.Repo == "" {
		return "", nil
	}
	repo, err := safegit.Find(w.RepoFolder(t.Repo))
	if err != nil {
		return "", err
	}
	return repo.Worktree(t.Dir)
}

// GitWritePaths returns the git folders that a commit in the task's worktree writes, or nothing for a task with no repo.
// They are the worktree's own git folder and the folders objects, refs and logs of the repo, which need not all exist.
// The repo's git folder itself is never one of them, because git runs the programs that its hooks and config name.
// A git link that does not lead into the task's repo gives a *safegit.GitFileError.
func (w *Workspaces) GitWritePaths(t task.Task) ([]string, error) {
	gitDir, err := w.GitFolder(t)
	if gitDir == "" {
		return nil, err
	}
	// GitFolder accepts only a folder in <common>/worktrees.
	common := filepath.Dir(filepath.Dir(gitDir))
	return []string{gitDir, filepath.Join(common, "objects"), filepath.Join(common, "refs"), filepath.Join(common, "logs")}, nil
}

// Remove deletes the folder of a task. A worktree's branch stays.
// A worktree must belong to the task's recorded repo. Otherwise git refuses to remove it, and Remove returns git's error.
func (w *Workspaces) Remove(t task.Task) error {
	dir := w.dir(t.ID)
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		return nil
	}
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err != nil {
		if err := os.RemoveAll(dir); err != nil {
			return fmt.Errorf("remove folder %s: %w", dir, err)
		}
		return nil
	}
	repo, err := safegit.Find(w.RepoFolder(t.Repo))
	if err != nil {
		return err
	}
	if _, err := w.git.Shared(repo, safegit.Offline, "worktree", "remove", "--force", dir); err != nil {
		return err
	}
	_, err = w.git.Shared(repo, safegit.Offline, "worktree", "prune")
	return err
}
