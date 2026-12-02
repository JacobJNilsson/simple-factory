package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/JacobJNilsson/simple-factory/internal/safegit"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// IntegrateError reports an integration that stopped. Step names the git step, and Reason holds git's message.
// The repo and the branch are unchanged after a stopped rebase, because the rebase runs in a scratch repo.
type IntegrateError struct {
	Step   string
	Reason error
}

func (e *IntegrateError) Error() string {
	return "integrate: " + e.Step + " failed: " + e.Reason.Error()
}

func (e *IntegrateError) Unwrap() error { return e.Reason }

// Integrate brings the task branch into the default branch of the repo folder. It forces nothing.
// It stops before a branch moves when the task's worktree holds uncommitted work or a git link of another repo.
// A repo with a remote but a task without a push URL gives a *NoPushURLError, and nothing moves.
// With a remote it fetches first, catches the default branch up to its remote copy, and pushes the new sha to the push URL at the end.
// It rebases the task branch onto the default branch, moves the task branch and its worktree, then fast-forwards the default branch.
// The repo folder must have the default branch checked out.
func (w *Workspaces) Integrate(t task.Task) error {
	repo, err := safegit.Find(w.RepoFolder(t.Repo))
	if err != nil {
		return &IntegrateError{Step: "find the repo", Reason: err}
	}
	remote, err := w.git.Shared(repo, safegit.Offline, "remote")
	if err != nil {
		return &IntegrateError{Step: "git remote", Reason: err}
	}
	hasRemote := remote != ""
	if hasRemote && t.PushURL == "" {
		return &NoPushURLError{Task: t.ID}
	}
	branch := w.BranchOf(t)
	old, err := branchTip(w.git, repo, branch)
	if err == nil && old == "" {
		err = fmt.Errorf("the repo has no branch %s", branch)
	}
	if err != nil {
		return &IntegrateError{Step: "find the task branch", Reason: err}
	}
	dir := w.dir(t.ID)
	if err := w.checkWork(repo, dir, old); err != nil {
		return err
	}
	base, err := w.catchUp(repo, hasRemote)
	if err != nil {
		return err
	}
	baseSHA, err := w.git.Shared(repo, safegit.Offline, "rev-parse", "--verify", "refs/heads/"+base+"^{commit}")
	if err != nil {
		return &IntegrateError{Step: "find the default branch", Reason: err}
	}
	next, err := w.git.Rebase(repo, old, baseSHA)
	if err != nil {
		return &IntegrateError{Step: "git rebase " + base, Reason: err}
	}
	if next != old {
		if err := w.moveBranch(repo, dir, branch, old, next); err != nil {
			return err
		}
	}
	if err := w.git.Merge(repo, next); err != nil {
		return &IntegrateError{Step: "git merge --ff-only " + branch, Reason: err}
	}
	if hasRemote {
		if err := w.git.Push(repo, safegit.Push{URL: t.PushURL, SHA: next, Branch: base, Plain: true}); err != nil {
			return &IntegrateError{Step: "push the default branch", Reason: err}
		}
	}
	return nil
}

// catchUp returns the name of the default branch.
// With a remote, it fetches origin and fast-forwards the default branch to its remote copy.
func (w *Workspaces) catchUp(repo safegit.Repo, hasRemote bool) (string, error) {
	if hasRemote {
		if _, err := fromRemote(w.git, repo, "origin", "fetch", "origin"); err != nil {
			return "", &IntegrateError{Step: "git fetch origin", Reason: err}
		}
	}
	base, err := defaultBranch(w.git, repo, hasRemote)
	if err != nil {
		return "", &IntegrateError{Step: "find the default branch", Reason: err}
	}
	if hasRemote {
		if err := w.git.Merge(repo, "refs/remotes/origin/"+base); err != nil {
			return "", &IntegrateError{Step: "git merge --ff-only origin/" + base, Reason: err}
		}
	}
	return base, nil
}

// checkWork stops integration when the worktree dir differs from the commit tip. A folder that is not a worktree passes.
// A git link that does not belong to repo gives a *safegit.GitFileError inside the *IntegrateError.
func (w *Workspaces) checkWork(repo safegit.Repo, dir, tip string) error {
	if !isWorktree(dir) {
		return nil
	}
	dirty, err := w.git.Status(repo, dir, tip)
	if err == nil && dirty {
		err = errors.New("the workspace holds uncommitted work")
	}
	if err != nil {
		return &IntegrateError{Step: "check for uncommitted work", Reason: err}
	}
	return nil
}

// moveBranch moves the task branch from the sha old to the sha next, and updates its worktree dir when one exists.
// It checks the worktree again first, and git refuses the move when the branch no longer points at old.
// When the worktree update fails, the branch moves back to old, unless something else moved it since.
func (w *Workspaces) moveBranch(repo safegit.Repo, dir, branch, old, next string) error {
	if err := w.checkWork(repo, dir, old); err != nil {
		return err
	}
	ref := "refs/heads/" + branch
	if _, err := w.git.Shared(repo, safegit.Offline, "update-ref", ref, next, old); err != nil {
		return &IntegrateError{Step: "move the task branch", Reason: err}
	}
	if !isWorktree(dir) {
		return nil
	}
	if err := w.git.Update(repo, dir, old, next); err != nil {
		_, backErr := w.git.Shared(repo, safegit.Offline, "update-ref", ref, old, next)
		return &IntegrateError{Step: "update the task worktree", Reason: errors.Join(err, backErr)}
	}
	return nil
}

// isWorktree reports whether dir holds a git checkout.
func isWorktree(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

// defaultBranch returns the default branch of a repo folder. With a remote it is the branch that origin/HEAD names.
// Without one, or when origin/HEAD is unset, it is the branch that the repo folder has checked out.
// The repo folder must have that branch checked out.
func defaultBranch(g *safegit.Runner, repo safegit.Repo, hasRemote bool) (string, error) {
	current, err := g.Shared(repo, safegit.Offline, "symbolic-ref", "--short", "HEAD")
	if err != nil {
		return "", err
	}
	if hasRemote {
		if head, err := g.Shared(repo, safegit.Offline, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
			name := strings.TrimPrefix(head, "origin/")
			if name != current {
				return "", fmt.Errorf("the repo folder has %s checked out, but the default branch is %s", current, name)
			}
		}
	}
	return current, nil
}
