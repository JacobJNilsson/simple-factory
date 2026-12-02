package safegit

import (
	"errors"
	"os"
	"path/filepath"
)

// Rebase rebases the commit tip onto the commit base and returns the sha of the new tip, or tip when it is already on base.
// It runs in a scratch repo that reads no config of repo and moves no ref of repo. The new commits go into repo's objects.
func (r *Runner) Rebase(repo Repo, tip, base string) (string, error) {
	scratch, err := r.scratch(repo)
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(scratch) }()
	work, err := os.MkdirTemp(r.folder, "work-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(work) }()
	vars := []string{
		"GIT_DIR=" + scratch,
		"GIT_WORK_TREE=" + work,
		"GIT_OBJECT_DIRECTORY=" + filepath.Join(repo.Common, "objects"),
		// The checkout must not fetch Git LFS files, because the rebase needs only the pointers.
		"GIT_LFS_SKIP_SMUDGE=1",
	}
	if _, err := r.run(work, Offline, vars, "checkout", "-q", "--detach", tip); err != nil {
		return "", err
	}
	if _, err := r.run(work, Offline, vars, "rebase", "-q", base); err != nil {
		return "", err
	}
	return r.run(work, Offline, vars, "rev-parse", "HEAD")
}

// Update moves the index and the files of the worktree dir from the commit from to the commit to, and moves no ref.
// It refuses to replace a local change or an untracked file, and it reads no config of repo.
// A git link that does not belong to repo gives a *GitFileError.
func (r *Runner) Update(repo Repo, dir, from, to string) error {
	gitDir, err := repo.Worktree(dir)
	if err != nil {
		return err
	}
	scratch, err := r.scratch(repo)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(scratch) }()
	if err := copyIndex(gitDir, scratch); err != nil {
		return err
	}
	vars := []string{
		"GIT_DIR=" + scratch,
		"GIT_WORK_TREE=" + dir,
		"GIT_ALTERNATE_OBJECT_DIRECTORIES=" + filepath.Join(repo.Common, "objects"),
	}
	if _, err := r.run(dir, Offline, vars, "read-tree", "-m", "-u", from, to); err != nil {
		return err
	}
	return replaceIndex(scratch, gitDir)
}

// replaceIndex moves the index in scratch, and any shared index file that gitDir lacks, into the git folder gitDir.
// It writes the index to index.lock first, as git does, so a running git call in the worktree makes it fail.
func replaceIndex(scratch, gitDir string) error {
	shared, err := filepath.Glob(filepath.Join(scratch, "sharedindex.*"))
	if err != nil {
		return err
	}
	for _, file := range shared {
		to := filepath.Join(gitDir, filepath.Base(file))
		if _, err := os.Lstat(to); err == nil {
			continue
		}
		if err := copyRegular(file, to); err != nil {
			return err
		}
	}
	body, err := os.ReadFile(filepath.Join(scratch, "index"))
	if err != nil {
		return err
	}
	lock := filepath.Join(gitDir, "index.lock")
	f, err := os.OpenFile(lock, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(body)
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(lock)
		return err
	}
	return os.Rename(lock, filepath.Join(gitDir, "index"))
}
