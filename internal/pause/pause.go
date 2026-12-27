// Package pause keeps the record that stops sfy from starting new work in a factory.
package pause

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/store"
)

// File is the file in a factory folder that exists while the factory is paused.
const File = "pause.json"

// The callers that may pause a factory.
const (
	Operator = "operator"
	Lead     = "lead"
)

// Pause tells when a pause began and who set it.
type Pause struct {
	Since time.Time `json:"since"`
	By    string    `json:"by"`
}

// Read returns the pause that applies to the factory folder home, and reports whether there is one.
// A file that sfy cannot read counts as a pause of the operator since the file's last change, so a lead cannot lift it.
func Read(home string) (Pause, bool) {
	path := filepath.Join(home, File)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Pause{}, false
	}
	var p Pause
	if err == nil && json.Unmarshal(data, &p) == nil && !p.Since.IsZero() && (p.By == Operator || p.By == Lead) {
		return p, true
	}
	p = Pause{By: Operator}
	if st, err := os.Lstat(path); err == nil {
		p.Since = st.ModTime()
	}
	return p, true
}

// Write pauses the factory for by and returns the pause that applies then.
// A pause that exists keeps its start, and a lead never replaces the operator.
func Write(home, by string, now time.Time) (Pause, error) {
	// Only sfy up and sfy factory-folder create a factory folder.
	if _, err := os.Stat(home); err != nil {
		return Pause{}, err
	}
	p, paused := Read(home)
	if paused && (p.By == by || by == Lead) {
		return p, nil
	}
	if !paused {
		p.Since = now
	}
	p.By = by
	data, err := json.Marshal(p)
	if err != nil {
		return Pause{}, err
	}
	return p, store.WriteFile(filepath.Join(home, File), append(data, '\n'))
}

// Remove ends the pause. It does nothing when there is none.
func Remove(home string) error {
	if err := os.Remove(filepath.Join(home, File)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
