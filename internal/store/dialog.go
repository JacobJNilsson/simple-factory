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

// The markers of a session are empty files in its folder.
const (
	// dialogMarker exists while a dialog is open in the session.
	dialogMarker = "dialog"
	// unprovenMarker exists from a start of the session until sfy sees the proof of that start.
	unprovenMarker = "unproven-start"
)

func (f files) marker(agent, name string) (string, error) {
	if !safeName.MatchString(agent) {
		return "", fmt.Errorf("store: invalid agent name %q", agent)
	}
	return filepath.Join(f.dir, "sessions", agent, name), nil
}

func (f files) DialogOpen(agent string) (bool, error) { return f.hasMarker(agent, dialogMarker) }

func (f files) SetDialog(agent string, open bool) error {
	return f.setMarker(agent, dialogMarker, open)
}

func (f files) StartUnproven(agent string) (bool, error) { return f.hasMarker(agent, unprovenMarker) }

func (f files) SetStartUnproven(agent string, unproven bool) error {
	return f.setMarker(agent, unprovenMarker, unproven)
}

func (f files) hasMarker(agent, name string) (bool, error) {
	path, err := f.marker(agent, name)
	if err != nil {
		return false, err
	}
	_, err = os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (f files) setMarker(agent, name string, set bool) error {
	path, err := f.marker(agent, name)
	if err != nil {
		return err
	}
	if !set {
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
