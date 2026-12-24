// Package share checks and reads the files that the lead shares with a task.
package share

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// MaxSize is the most bytes that a shared file may have.
const MaxSize = 1 << 20

// File is a file that passed the checks.
type File struct {
	// Name is the base name of the file.
	Name string
	Data []byte
}

// credentialNames holds the patterns of the base names that mark a file with a password, a token or a key.
var credentialNames = []string{
	".env", ".env.*", ".netrc", ".claude.json", ".credentials.json", ".git-credentials", ".npmrc", ".pypirc",
	"credentials", "credentials.json", "token", "legacy-token", "id_rsa", "id_dsa", "id_ecdsa", "id_ed25519",
	"*.pem", "*.key", "*.p12", "*.pfx", "*.kdbx",
}

// RefusedError reports a file that Read does not accept.
type RefusedError struct {
	// Path is the path as the caller gave it, and Reason says why the file may not be shared.
	Path, Reason string
}

func (e *RefusedError) Error() string { return e.Path + ": " + e.Reason }

var errTooLarge = errors.New("it is larger than 1 MiB")

// checked is a file that passed the checks and that sfy has not read yet.
type checked struct {
	// path is the path as the caller gave it, and resolved is the same file with no link in its folder.
	path, resolved string
	info           os.FileInfo
}

// Read returns the files at paths, and refuses one that is or lies in a path of denied, where a leading ~/ means the home folder.
// When it refuses any file, it returns no file and an error that holds a RefusedError for each refused one.
func Read(paths, denied []string) ([]File, error) {
	denied, err := expandHome(denied)
	if err != nil {
		return nil, err
	}
	names := map[string]int{}
	for _, path := range paths {
		names[filepath.Base(path)]++
	}
	var accepted []checked
	var refused []error
	for _, path := range paths {
		c, err := check(path, denied)
		if name := filepath.Base(path); err == nil && names[name] > 1 {
			err = fmt.Errorf("another file of this call has the name %s", name)
		}
		if err != nil {
			refused = append(refused, &RefusedError{path, err.Error()})
			continue
		}
		accepted = append(accepted, c)
	}
	if len(refused) > 0 {
		return nil, errors.Join(refused...)
	}
	files := make([]File, 0, len(accepted))
	for _, c := range accepted {
		data, err := read(c)
		if err != nil {
			return nil, &RefusedError{c.path, err.Error()}
		}
		files = append(files, File{Name: filepath.Base(c.path), Data: data})
	}
	return files, nil
}

// check applies every rule that needs no other file of the call.
func check(path string, denied []string) (checked, error) {
	folder, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return checked{}, err
	}
	c := checked{path: path, resolved: filepath.Join(folder, filepath.Base(path))}
	if c.info, err = os.Lstat(c.resolved); err != nil {
		return c, err
	}
	switch mode := c.info.Mode(); {
	case mode.IsDir():
		return c, errors.New("it is a folder")
	case mode&os.ModeSymlink != 0:
		return c, errors.New("it is a symbolic link")
	case !mode.IsRegular():
		return c, errors.New("it is not a regular file")
	case c.info.Size() > MaxSize:
		return c, errTooLarge
	}
	for _, d := range denied {
		if within(c.resolved, d) {
			return c, fmt.Errorf("workers may not read %s", d)
		}
	}
	if slices.ContainsFunc(credentialNames, func(pattern string) bool {
		// Match fails only on a bad pattern, and the patterns are constants.
		ok, _ := filepath.Match(pattern, filepath.Base(path))
		return ok
	}) {
		return c, errors.New("its name marks a credential file")
	}
	return c, nil
}

// within reports whether the file at path is denied or lies in it, after the links in denied are resolved.
func within(path, denied string) bool {
	// A denied path that does not resolve, such as a missing one, counts as it is written.
	if resolved, err := filepath.EvalSymlinks(denied); err == nil {
		denied = resolved
	}
	rel, err := filepath.Rel(denied, path)
	return err == nil && filepath.IsLocal(rel)
}

// read returns the bytes of the file that check saw, and fails when another file took its place or it grew too large.
func read(c checked) ([]byte, error) {
	// O_NONBLOCK keeps a pipe that replaced the file from blocking the open.
	f, err := os.OpenFile(c.resolved, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, c.info) {
		return nil, errors.New("it changed while sfy read it")
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxSize+1))
	if err == nil && len(data) > MaxSize {
		err = errTooLarge
	}
	return data, err
}

func expandHome(paths []string) ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if rest, ok := strings.CutPrefix(p, "~/"); ok {
			p = filepath.Join(home, rest)
		}
		out = append(out, p)
	}
	return out, nil
}
