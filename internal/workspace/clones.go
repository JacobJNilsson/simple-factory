package workspace

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// RemoveClones removes the clones in a no-repo task's workspace that hold no work, and returns the clones it kept.
// It keeps every clone, because sfy cannot yet tell whether a clone holds work.
func (w *Workspaces) RemoveClones(t task.Task) (kept []string, err error) {
	return findClones(w.dir(t.ID))
}

// findClones returns the clones below root, sorted. A clone is a folder that holds a .git folder, file or link.
// It returns none when root itself holds .git or does not exist, and it skips links and subfolders that it cannot read.
func findClones(root string) ([]string, error) {
	if _, err := os.Lstat(filepath.Join(root, ".git")); err == nil {
		return nil, nil
	}
	var clones []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == root {
				return err
			}
			return fs.SkipDir
		}
		if path == root || !d.IsDir() {
			return nil
		}
		if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
			clones = append(clones, path)
			// A clone inside a clone counts as part of the outer clone.
			return fs.SkipDir
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find clones in %s: %w", root, err)
	}
	slices.Sort(clones)
	return clones, nil
}
