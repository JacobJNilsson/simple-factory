package safegit

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// ErrReftable says that a repo keeps its refs in git's reftable format, which the anchor does not support.
var ErrReftable = errors.New("the repo uses reftable refs, which sfy does not support")

// worktreeSubcommands are the git subcommands that RunInWorktree allows.
var worktreeSubcommands = []string{"status", "rebase"}

// RunInWorktree runs git status or git rebase in dir, with the git folder and config that git finds from dir.
// It refuses every other subcommand.
func (r *Runner) RunInWorktree(dir string, n Network, args ...string) (string, error) {
	if sub := subcommand(args); !slices.Contains(worktreeSubcommands, sub) {
		return "", fmt.Errorf("git %s: sfy runs only status and rebase in a worktree", sub)
	}
	return r.run(dir, n, nil, args...)
}

// Shared runs git on the repo's shared config and refs, from an anchor in sfy's own folder, and returns its trimmed output.
// The anchor is a git folder with a copy of the HEAD file in repo.Dir, so git reads no other file of repo.Dir.
// It runs from the anchor and has no worktree of its own, so give absolute paths.
func (r *Runner) Shared(repo Repo, n Network, args ...string) (string, error) {
	anchor, err := r.anchor(repo)
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(anchor) }()
	return r.run(anchor, n, anchorVars(anchor, repo), args...)
}

// Merge fast-forwards the branch that repo has checked out to commit, and updates repo's index and files.
// It refuses a merge that is not a fast-forward or that would replace a local change.
func (r *Runner) Merge(repo Repo, commit string) error {
	anchor, err := r.anchor(repo)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(anchor) }()
	vars := append(anchorVars(anchor, repo), "GIT_WORK_TREE="+repo.Root, "GIT_INDEX_FILE="+filepath.Join(repo.Dir, "index"))
	_, err = r.run(repo.Root, Offline, vars, "merge", "--ff-only", commit)
	return err
}

// anchor makes a new git folder in sfy's own folder and returns it. The caller removes it.
// Its HEAD file copies the one in repo.Dir, and its commondir file names repo.Common.
func (r *Runner) anchor(repo Repo) (string, error) {
	if _, err := os.Lstat(filepath.Join(repo.Common, "reftable")); err == nil {
		return "", ErrReftable
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	head, err := Head(repo.Dir)
	if err != nil {
		return "", err
	}
	anchor, err := os.MkdirTemp(r.folder, "anchor-")
	if err != nil {
		return "", err
	}
	for name, body := range map[string]string{"HEAD": head, "commondir": repo.Common} {
		if err := os.WriteFile(filepath.Join(anchor, name), []byte(body+"\n"), 0o600); err != nil {
			_ = os.RemoveAll(anchor)
			return "", err
		}
	}
	return anchor, nil
}

// anchorVars returns the variables that point git at anchor and repo.Common.
// Git needs both the commondir file and GIT_COMMON_DIR to take repo.Common as the shared folder.
func anchorVars(anchor string, repo Repo) []string {
	return []string{"GIT_DIR=" + anchor, "GIT_COMMON_DIR=" + repo.Common}
}
