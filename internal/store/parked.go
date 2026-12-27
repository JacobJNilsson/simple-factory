package store

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// ParkEntry is what a pause holds back for one session of a task. Agent is the claude agent of that session.
type ParkEntry struct {
	Agent string `json:"agent"`
	// Prompt is the first message of a parked start, and Resume is true when the start continues the recorded conversation.
	Prompt string `json:"prompt,omitempty"`
	Resume bool   `json:"resume,omitempty"`
	GoOn   bool   `json:"go_on,omitempty"` // The task waited for the session when the pause began.
	Push   bool   `json:"push,omitempty"`  // The start asks for a push, so it is stale once the task leaves its push wait.
}

// The entries have their own file, so a save of the task keeps them.
func (f files) Parked(id string) (map[string]ParkEntry, error) {
	d, err := f.taskDir(id)
	if err != nil {
		return nil, err
	}
	entries := map[string]ParkEntry{}
	data, err := os.ReadFile(filepath.Join(d, "parked.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return entries, nil
	}
	if err != nil {
		return nil, err
	}
	return entries, json.Unmarshal(data, &entries)
}

func (f files) Park(id, session string, p ParkEntry) error {
	entries, err := f.Parked(id)
	if err != nil {
		return err
	}
	entries[session] = p
	return f.saveParked(id, entries)
}

func (f files) Unpark(id, session string) error {
	entries, err := f.Parked(id)
	if _, ok := entries[session]; err != nil || !ok {
		return err
	}
	delete(entries, session)
	return f.saveParked(id, entries)
}

func (f files) saveParked(id string, entries map[string]ParkEntry) error {
	d, err := f.taskDir(id)
	if err != nil {
		return err
	}
	data, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(d, "parked.json"), data)
}
