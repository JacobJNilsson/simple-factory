// Package sessiontmp gives each worker and reviewer session a temporary folder of its own.
package sessiontmp

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Folders hands out the temporary folders of one factory's sessions.
type Folders struct {
	// Home is the factory folder. It records the folder of each session in sessions/<name>/tmp-folder.
	Home string
	// Root holds the folders. All factories of a user share it.
	Root string
}

// NotFolderError reports a root that holds a link or a file.
type NotFolderError struct{ Path string }

func (e *NotFolderError) Error() string {
	return e.Path + " must be a folder, not a link or a file"
}

// For returns the temporary folder of the session of name, with mode 0700, and creates it when it is missing.
// Until SetAside, a name keeps its path, also after someone removed the folder.
func (f Folders) For(name string) (string, error) {
	if err := f.makeRoot(); err != nil {
		return "", fmt.Errorf("sessiontmp: %w", err)
	}
	record := f.record(name)
	// An unreadable record gets a new folder, as a missing one does.
	if dir, _ := f.recorded(record); dir != "" {
		err := os.Mkdir(dir, 0o700)
		if err == nil {
			return dir, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", fmt.Errorf("sessiontmp: %w", err)
		}
		// A link or a file at the path gets a new folder instead.
		if st, err := os.Lstat(dir); err == nil && st.IsDir() {
			return dir, nil
		}
	}
	dir, err := f.create(record)
	if err != nil {
		return "", fmt.Errorf("sessiontmp: %w", err)
	}
	return dir, nil
}

// setAsideSuffix ends the name of a folder that waits for its deletion. No folder of For has a dot in its name.
const setAsideSuffix = ".old"

// SetAside renames the folder of the session of name and removes its record, so For gives the name a new folder.
// It returns the call that deletes the renamed folder. For a name without a folder, the call does nothing.
// The record stays when the folder cannot be renamed, so a later SetAside tries again.
func (f Folders) SetAside(name string) (func() error, error) {
	nothing := func() error { return nil }
	record := f.record(name)
	dir, err := f.recorded(record)
	if errors.Is(err, fs.ErrNotExist) {
		return nothing, nil
	}
	deletion := nothing
	if err == nil && dir != "" {
		old := dir + setAsideSuffix
		deletion = func() error { return f.deleteBelowRoot(old) }
		err = f.renameBelowRoot(dir, old)
	}
	if err == nil {
		err = os.Remove(record)
	}
	if err != nil {
		return nil, fmt.Errorf("sessiontmp: %w", err)
	}
	return deletion, nil
}

// DeleteSetAside deletes every folder in the root that SetAside renamed, also those of other factories.
func (f Folders) DeleteSetAside() error {
	if err := f.checkRoot(); err != nil {
		return fmt.Errorf("sessiontmp: %w", err)
	}
	entries, err := os.ReadDir(f.Root)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("sessiontmp: %w", err)
	}
	var errs []error
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), setAsideSuffix) {
			errs = append(errs, f.deleteBelowRoot(filepath.Join(f.Root, e.Name())))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("sessiontmp: %w", err)
	}
	return nil
}

// Sweep sets aside the folder of each recorded session whose name keep refuses. DeleteSetAside deletes these folders.
func (f Folders) Sweep(keep func(name string) bool) error {
	sessions, err := os.ReadDir(filepath.Join(f.Home, "sessions"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("sessiontmp: %w", err)
	}
	var errs []error
	for _, s := range sessions {
		if keep(s.Name()) || !s.IsDir() {
			continue
		}
		if _, err := f.SetAside(s.Name()); err != nil {
			errs = append(errs, fmt.Errorf("session %s: %w", s.Name(), err))
		}
	}
	return errors.Join(errs...)
}

// renameBelowRoot renames dir to old, both directly below the root. A missing dir needs no rename.
func (f Folders) renameBelowRoot(dir, old string) error {
	if err := f.checkRoot(); err != nil {
		return err
	}
	err := os.Rename(dir, old)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// checkRoot refuses a link or a file at the root. A link would lead a rename or a deletion outside it.
// A missing root passes.
func (f Folders) checkRoot() error {
	st, err := os.Lstat(f.Root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return &NotFolderError{Path: f.Root}
	}
	return nil
}

// deleteBelowRoot deletes dir, which lies directly below the root. A link at dir goes, and its target stays.
// A missing dir gives no error, also when another process deletes it at the same time.
func (f Folders) deleteBelowRoot(dir string) error {
	if err := f.checkRoot(); err != nil {
		return err
	}
	err := os.RemoveAll(dir)
	// A folder without the write permission, as in a Go module cache, keeps its files.
	if errors.Is(err, fs.ErrPermission) {
		makeWritable(dir)
		err = os.RemoveAll(dir)
	}
	return err
}

// makeWritable gives the folder dir and each folder in it the mode 0700. It changes no mode outside dir.
// It skips what it cannot change, because the deletion that follows reports what stays.
func makeWritable(dir string) {
	before, err := os.Lstat(dir)
	if err != nil || !before.IsDir() {
		return
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	// OpenRoot follows a link, which may have taken the place of the folder after Lstat.
	if opened, err := root.Stat("."); err != nil || !os.SameFile(before, opened) {
		return
	}
	makeWritableIn(root, ".")
}

// makeWritableIn does the work of makeWritable for the folder at path in root.
// root refuses a path that a link leads out of it, also a link that takes the place of a folder during the walk.
func makeWritableIn(root *os.Root, path string) {
	_ = root.Chmod(path, 0o700)
	// Without O_NONBLOCK, the open waits for a writer when a pipe takes the place of the folder.
	folder, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return
	}
	// A partial list still names folders to change.
	entries, _ := folder.ReadDir(-1)
	_ = folder.Close()
	for _, e := range entries {
		if e.IsDir() {
			makeWritableIn(root, filepath.Join(path, e.Name()))
		}
	}
}

// makeRoot creates the root with mode 0700. It refuses a link, which could point at a folder that other users or sessions read.
func (f Folders) makeRoot() error {
	// The factory folder can lie elsewhere, so the parent of the root may be missing.
	if err := os.MkdirAll(filepath.Dir(f.Root), 0o700); err != nil {
		return err
	}
	if err := os.Mkdir(f.Root, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	st, err := os.Lstat(f.Root)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return &NotFolderError{Path: f.Root}
	}
	return os.Chmod(f.Root, 0o700)
}

// record returns the path of the file that holds the folder of the session of name.
func (f Folders) record(name string) string {
	return filepath.Join(f.Home, "sessions", name, "tmp-folder")
}

// recorded returns the path in the record file, or "" when the file holds no path directly below the root.
func (f Folders) recorded(record string) (string, error) {
	b, err := os.ReadFile(record)
	dir := string(b)
	if err != nil || dir != filepath.Join(f.Root, filepath.Base(dir)) {
		return "", err
	}
	return dir, nil
}

// create makes a folder with a new random name and records it.
// The record comes first, so a crash leaves no folder without a record.
func (f Folders) create(record string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(record), 0o700); err != nil {
		return "", err
	}
	// Names are short, because a Unix socket path below the folder has a small limit.
	// A name can be taken, so a few more tries follow.
	for range 10 {
		dir := filepath.Join(f.Root, strings.ToLower(rand.Text()[:6]))
		if err := replaceFile(record, dir); err != nil {
			return "", err
		}
		err := os.Mkdir(dir, 0o700)
		if err == nil {
			return dir, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	return "", fmt.Errorf("found no free folder name in %s", f.Root)
}

// replaceFile puts text in the file at path in one step, with mode 0600.
func replaceFile(path, text string) error {
	f, err := os.CreateTemp(filepath.Dir(path), "new-*")
	if err != nil {
		return err
	}
	// After the rename the temporary name is gone, so the removal then does nothing.
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.WriteString(text)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
