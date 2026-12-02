// Package safegit finds a repo and checks a worktree's git link by reading files, and runs git with settings that no repo can change.
// It is the only package of sfy that starts git.
package safegit

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// maxLinkSize is the largest .git, gitdir or HEAD file that sfy reads. Git writes one short line, so a larger file is not git's.
const maxLinkSize = 4 << 10

// ErrNoRepo says that neither a folder nor any folder above it holds a repo.
var ErrNoRepo = errors.New("no git repo")

// Repo names the folders of one repo, each with its links resolved.
type Repo struct {
	// Root is the folder that holds .git, or the bare repo itself.
	Root string
	// Dir is the repo's git folder. It is the worktree's own folder for a linked worktree.
	Dir string
	// Common is the git folder that all worktrees of the repo share. It equals Dir outside a linked worktree.
	Common string
}

// GitFileError says that the .git file of the worktree Dir does not name a worktree of the trusted repo.
type GitFileError struct {
	Dir string
}

func (e *GitFileError) Error() string {
	return fmt.Sprintf("the git link of workspace %s does not match its repo", e.Dir)
}

// Find returns the repo of folder, from folder or the nearest folder above it with a .git entry or a bare repo.
// It ignores a commondir file in a .git folder, because git reads that file even in a main checkout.
func Find(folder string) (Repo, error) {
	dir, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return Repo{}, err
	}
	for {
		repo, found, err := repoAt(dir)
		if found || err != nil {
			return repo, err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return Repo{}, ErrNoRepo
		}
		dir = parent
	}
}

// repoAt returns the repo whose root is dir, and false when dir is not the root of a repo.
func repoAt(dir string) (Repo, bool, error) {
	link := filepath.Join(dir, ".git")
	info, err := os.Stat(link)
	switch {
	case err == nil && info.IsDir():
		gitDir, err := filepath.EvalSymlinks(link)
		return Repo{Root: dir, Dir: gitDir, Common: gitDir}, true, err
	case err == nil && info.Mode().IsRegular():
		repo, err := linkedRepo(dir)
		return repo, true, err
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return Repo{}, false, err
	case isBare(dir):
		return Repo{Root: dir, Dir: dir, Common: dir}, true, nil
	}
	return Repo{}, false, nil
}

// linkedRepo returns the repo of root, whose .git file names its git folder.
// A git folder in <common>/worktrees/ belongs to a linked worktree, and its gitdir file must name root's .git file.
func linkedRepo(root string) (Repo, error) {
	gitDir, err := readLink(filepath.Join(root, ".git"), root)
	if err != nil {
		return Repo{}, err
	}
	if gitDir, err = filepath.EvalSymlinks(gitDir); err != nil {
		return Repo{}, err
	}
	repo := Repo{Root: root, Dir: gitDir, Common: gitDir}
	if filepath.Base(filepath.Dir(gitDir)) != "worktrees" {
		return repo, nil
	}
	if err := checkBackLink(gitDir, root); err != nil {
		return Repo{}, err
	}
	repo.Common = filepath.Dir(filepath.Dir(gitDir))
	return repo, nil
}

// isBare reports whether dir looks like a bare repo: a HEAD file and the folders objects and refs.
func isBare(dir string) bool {
	head, err := os.Stat(filepath.Join(dir, "HEAD"))
	if err != nil || !head.Mode().IsRegular() {
		return false
	}
	for _, name := range []string{"objects", "refs"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || !info.IsDir() {
			return false
		}
	}
	return true
}

// MainRoot returns the main checkout of the repo, or Root for a submodule or a bare repo.
func (r Repo) MainRoot() string {
	if filepath.Base(r.Common) == ".git" {
		return filepath.Dir(r.Common)
	}
	return r.Root
}

// Worktree returns the git folder of the worktree dir after it checks that the folder belongs to r.
// The folder must be <Common>/worktrees/<name>, with no symbolic link in its path, and its gitdir file must name dir's .git file.
// Any other git link gives a *GitFileError.
func (r Repo) Worktree(dir string) (string, error) {
	gitDir, err := r.worktree(dir)
	if err != nil {
		return "", &GitFileError{Dir: dir}
	}
	return gitDir, nil
}

func (r Repo) worktree(dir string) (string, error) {
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	gitDir, err := readLink(filepath.Join(dir, ".git"), dir)
	if err != nil {
		return "", err
	}
	worktrees := filepath.Join(r.Common, "worktrees")
	if filepath.Dir(gitDir) != worktrees {
		return "", errors.New("the git folder is not in the repo's worktrees folder")
	}
	for _, folder := range []string{worktrees, gitDir} {
		if info, err := os.Lstat(folder); err != nil || !info.IsDir() {
			return "", errors.New("the git folder is not a real folder")
		}
	}
	if resolved, err := filepath.EvalSymlinks(gitDir); err != nil || resolved != gitDir {
		return "", errors.New("the git folder has a link on its path")
	}
	return gitDir, checkBackLink(gitDir, dir)
}

// checkBackLink checks that the gitdir file of a worktree's git folder names the .git file in root.
// It resolves the folder that holds .git, but never .git itself.
func checkBackLink(gitDir, root string) error {
	back, err := readLink(filepath.Join(gitDir, "gitdir"), gitDir)
	if err != nil {
		return err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(back))
	if err != nil || filepath.Base(back) != ".git" || parent != root {
		return &GitFileError{Dir: root}
	}
	return nil
}

// readLink returns the path that a .git or gitdir file names, cleaned and made absolute from base.
// A .git file holds one "gitdir: <path>" line, and a gitdir file holds one path line.
func readLink(file, base string) (string, error) {
	line, err := readLine(file)
	if err != nil {
		return "", err
	}
	ok := true
	if filepath.Base(file) == ".git" {
		line, ok = strings.CutPrefix(line, "gitdir: ")
	}
	if !ok || line == "" || strings.ContainsAny(line, "\r\n") {
		return "", fmt.Errorf("%s does not hold one path line", file)
	}
	if !filepath.IsAbs(line) {
		line = filepath.Join(base, line)
	}
	return filepath.Clean(line), nil
}

// Head returns the content of the HEAD file in gitDir without its final newline, such as "ref: refs/heads/main".
// HEAD must be a regular file of at most 4 KiB.
func Head(gitDir string) (string, error) {
	return readLine(filepath.Join(gitDir, "HEAD"))
}

// readLine returns the content of a regular file of at most maxLinkSize bytes, without its final newline.
func readLine(file string) (string, error) {
	info, err := os.Lstat(file)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > maxLinkSize {
		return "", fmt.Errorf("%s is not a small regular file", file)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(string(b), "\n"), nil
}
