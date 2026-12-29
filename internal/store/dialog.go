package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// pauseNotedFile is the empty file that exists while the engine has told the lead of a pause and not yet of its end.
const pauseNotedFile = "pause-noted"

func (f files) PauseNoted() (bool, error) {
	_, err := os.Stat(filepath.Join(f.dir, pauseNotedFile))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (f files) SetPauseNoted(noted bool) error {
	path := filepath.Join(f.dir, pauseNotedFile)
	if noted {
		return writeFile(path, nil)
	}
	if err := os.Remove(path); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// restartNoteFile is the file that holds the restart note that waits for the lead.
const restartNoteFile = "restart-note"

func (f files) RestartNote() (string, error) {
	b, err := os.ReadFile(filepath.Join(f.dir, restartNoteFile))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return string(b), err
}

func (f files) SetRestartNote(note string) error {
	path := filepath.Join(f.dir, restartNoteFile)
	if note != "" {
		return writeFile(path, []byte(note))
	}
	if err := os.Remove(path); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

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
