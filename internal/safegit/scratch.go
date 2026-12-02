package safegit

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Status reports whether the worktree dir holds a change, an untracked file or a populated submodule that the commit tip lacks.
// A git link that does not belong to repo gives a *GitFileError, and git runs in a scratch repo that reads no config of repo.
func (r *Runner) Status(repo Repo, dir, tip string) (bool, error) {
	gitDir, err := repo.Worktree(dir)
	if err != nil {
		return false, err
	}
	scratch, err := r.scratch(repo)
	if err != nil {
		return false, err
	}
	defer func() { _ = os.RemoveAll(scratch) }()
	if err := copyIndex(gitDir, scratch); err != nil {
		return false, err
	}
	if err := os.WriteFile(filepath.Join(scratch, "HEAD"), []byte(tip+"\n"), 0o600); err != nil {
		return false, err
	}
	vars := []string{
		"GIT_DIR=" + scratch,
		"GIT_WORK_TREE=" + dir,
		"GIT_ALTERNATE_OBJECT_DIRECTORIES=" + filepath.Join(repo.Common, "objects"),
	}
	if populated, err := r.populatedSubmodule(dir, vars); populated || err != nil {
		return populated, err
	}
	// Git never starts in a submodule, because it would read that submodule's config.
	out, err := r.run(dir, Offline, vars, "status", "--porcelain", "--ignore-submodules=all")
	return out != "", err
}

// scratch makes a new bare repo in sfy's own folder, with the object format of repo, and returns it for the caller to remove.
// The scratch repo has only sfy's config and no objects, refs or hooks of its own.
func (r *Runner) scratch(repo Repo) (string, error) {
	format, err := r.Shared(repo, Offline, "rev-parse", "--show-object-format")
	if err != nil {
		return "", err
	}
	return r.emptyRepo("--object-format=" + format)
}

// emptyRepo makes a new bare repo in sfy's own folder with the init options and returns it for the caller to remove.
func (r *Runner) emptyRepo(options ...string) (string, error) {
	scratch, err := os.MkdirTemp(r.folder, "scratch-")
	if err != nil {
		return "", err
	}
	args := append(append([]string{"init", "-q", "--bare", "--template="}, options...), scratch)
	if _, err := r.run(r.folder, Offline, nil, args...); err != nil {
		_ = os.RemoveAll(scratch)
		return "", err
	}
	return scratch, nil
}

// copyIndex copies the index of the worktree's git folder gitDir, and the shared index files of a split index, into scratch.
// It refuses a file that is not a regular file, and it skips a missing one.
func copyIndex(gitDir, scratch string) error {
	shared, err := filepath.Glob(filepath.Join(gitDir, "sharedindex.*"))
	if err != nil {
		return err
	}
	for _, file := range append([]string{filepath.Join(gitDir, "index")}, shared...) {
		if err := copyRegular(file, filepath.Join(scratch, filepath.Base(file))); err != nil {
			return err
		}
	}
	return nil
}

// copyRegular copies the regular file from to the new file to. A missing file is not an error, and to then stays absent.
func copyRegular(from, to string) error {
	info, err := os.Lstat(from)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", from)
	}
	body, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, body, 0o600)
}

// populatedSubmodule reports whether the index in vars lists a submodule whose folder in dir holds a .git entry.
// It reads only the index and the folders, so git never starts inside a submodule.
func (r *Runner) populatedSubmodule(dir string, vars []string) (bool, error) {
	out, err := r.run(dir, Offline, vars, "ls-files", "-s", "-z")
	if err != nil {
		return false, err
	}
	for _, entry := range strings.Split(out, "\x00") {
		meta, path, ok := strings.Cut(entry, "\t")
		if !ok || !strings.HasPrefix(meta, "160000 ") {
			continue
		}
		if _, err := os.Lstat(filepath.Join(dir, path, ".git")); err == nil {
			return true, nil
		}
	}
	return false, nil
}
