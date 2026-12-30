package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

// withKey is the key of the config.toml of ~/.sfy that lists the bases of each new factory.
const withKey = "with"

// MachineWith returns the folders of the key with in the config.toml of ~/.sfy, lowest first.
// A ~ at the start of a folder stands for userHome. A missing file or key gives none.
func MachineWith(userHome string) ([]string, error) {
	file := filepath.Join(DefaultHome(userHome), "config.toml")
	var c struct {
		With []string `toml:"with"`
	}
	_, err := toml.DecodeFile(file, &c)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("config: %s: %w", file, err)
	}
	for i, dir := range c.With {
		if dir == "~" || strings.HasPrefix(dir, "~/") {
			c.With[i] = filepath.Join(userHome, dir[1:])
		}
	}
	return c.With, nil
}

// RefusedBaseError is a folder that sfy does not add to a bases file.
type RefusedBaseError struct {
	// Source says where the folder comes from, such as --with.
	Source string
	Dir    string
	Reason string
}

func (e *RefusedBaseError) Error() string {
	return fmt.Sprintf("config: %s: base %s: %s. Name a folder outside this factory that you own and that group and others cannot write (chmod go-w)", e.Source, e.Dir, e.Reason)
}

// CheckNewBases returns a *RefusedBaseError for the first of dirs that sfy would refuse in the bases file of a factory.
// The factory has the factory folder home and the working folder work. home is empty when the factory folder does not exist yet.
func CheckNewBases(home, work, userHome, source string, dirs []string) error {
	taken := takenFolders(home, work, userHome)
	for _, dir := range dirs {
		_, reason := baseRefusal(dir, os.Geteuid(), taken)
		// The bases file holds one folder on each line, and a read trims the line.
		if reason == "" && (dir != strings.TrimSpace(dir) || strings.Contains(dir, "\n")) {
			reason = "has a name that a line of the bases file cannot hold"
		}
		if reason != "" {
			return &RefusedBaseError{Source: source, Dir: dir, Reason: reason}
		}
	}
	return nil
}

// AddBases appends each of dirs that the bases file of the factory folder home does not list, and reports whether it added one.
// It keeps the other lines, and it creates the folder and the file when they are missing.
func AddBases(home string, dirs []string) (bool, error) {
	file := filepath.Join(home, BasesFile)
	text, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, fmt.Errorf("config: %w", err)
	}
	added := unlisted(string(text), dirs)
	if added == "" {
		return false, nil
	}
	if len(text) > 0 && text[len(text)-1] != '\n' {
		added = "\n" + added
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return false, err
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return false, err
	}
	_, err = f.WriteString(added)
	return true, errors.Join(err, f.Close())
}

// unlisted returns a line for each of dirs that the text of a bases file does not list.
func unlisted(text string, dirs []string) string {
	listed := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		if dir := strings.TrimSpace(line); filepath.IsAbs(dir) {
			listed[CanonicalPath(dir)] = true
		}
	}
	var lines strings.Builder
	for _, dir := range dirs {
		if key := CanonicalPath(dir); !listed[key] {
			listed[key] = true
			lines.WriteString(dir + "\n")
		}
	}
	return lines.String()
}
