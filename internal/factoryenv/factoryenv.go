// Package factoryenv reads the env file of a factory, whose variables sfy gives to its sessions, checks and git calls.
package factoryenv

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/JacobJNilsson/simple-factory/internal/config"
)

var validName = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

var reservedNames = []string{
	"PATH", "HOME", "USER", "LOGNAME", "SHELL", "TERM", "LANG", "TMPDIR", "SSH_AUTH_SOCK",
	"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN",
	// A shell or Node.js runs what these name, at the start of each program.
	"BASH_ENV", "ENV", "NODE_OPTIONS",
}

// The CLAUDE_ prefix holds the login and the folders of Claude Code, such as the session's temporary folder.
var reservedPrefixes = []string{"SFY_", "GIT_", "LD_", "DYLD_", "CLAUDE_"}

// Error reports why sfy refuses the env file. It holds no text of the file, because that text may be a secret.
type Error struct {
	Path string
	// Line is the number of the refused line, or 0 when sfy refuses the whole file.
	Line int
	Why  string
}

func (e *Error) Error() string {
	if e.Line == 0 {
		return fmt.Sprintf("%s %s", e.Path, e.Why)
	}
	return fmt.Sprintf("%s line %d %s", e.Path, e.Line, e.Why)
}

// Path returns the env file of the factory folder home.
func Path(home string) string { return filepath.Join(home, config.PrivateFolder, "env") }

// Reserved reports whether the env file may not set the variable name.
func Reserved(name string) bool {
	return slices.Contains(reservedNames, name) ||
		slices.ContainsFunc(reservedPrefixes, func(p string) bool { return strings.HasPrefix(name, p) })
}

// Read returns the NAME=value entries of the env file of the factory folder home. A missing file and an empty home give none.
// A file that breaks the rules gives no entry and an error, which is an *Error unless the file cannot be read.
func Read(home string) ([]string, error) {
	if home == "" {
		return nil, nil
	}
	path := Path(home)
	// O_NONBLOCK keeps the open of a named pipe from waiting for a writer.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case errors.Is(err, syscall.ELOOP):
		return nil, &Error{Path: path, Why: "is a link"}
	case err != nil:
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		return nil, &Error{Path: path, Why: "must be a regular file with mode 0600"}
	}
	text, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	return parse(path, string(text))
}

// parse returns the entries of the text of the env file at path.
func parse(path, text string) ([]string, error) {
	if text == "" {
		return nil, nil
	}
	var entries []string
	seen := map[string]bool{}
	for i, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		name, _, found := strings.Cut(line, "=")
		why := ""
		switch {
		// A NUL separates the entries of a session's environment file, so it would start another variable.
		case !found || !validName.MatchString(name) || strings.ContainsAny(line, "\x00\r"):
			why = "is not NAME=value"
		case Reserved(name):
			why = "sets a reserved name"
		case seen[name]:
			why = "sets a name again"
		}
		if why != "" {
			return nil, &Error{Path: path, Line: i + 1, Why: why}
		}
		seen[name] = true
		entries = append(entries, line)
	}
	return entries, nil
}
