package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// dialogMarker returns the path of the empty file that exists while a dialog is open in the session of agent.
func (f files) dialogMarker(agent string) (string, error) {
	if !safeName.MatchString(agent) {
		return "", fmt.Errorf("store: invalid agent name %q", agent)
	}
	return filepath.Join(f.dir, "sessions", agent, "dialog"), nil
}

func (f files) DialogOpen(agent string) (bool, error) {
	path, err := f.dialogMarker(agent)
	if err != nil {
		return false, err
	}
	_, err = os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (f files) SetDialog(agent string, open bool) error {
	path, err := f.dialogMarker(agent)
	if err != nil {
		return err
	}
	if !open {
		if err := os.Remove(path); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, nil, 0o600)
}
