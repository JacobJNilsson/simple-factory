// Package pause keeps the records that stop sfy from starting new work in one factory or in all of them.
package pause

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/store"
)

const (
	// File is the file in a factory folder that exists while the factory is paused.
	File = "pause.json"
	// AllFile is the file in the default factory folder that exists while all factories are paused.
	AllFile = "pause-all.json"
	// rightFile is the empty file in a factory folder whose lead may pause other factories.
	rightFile = "pause-others"
)

// The callers that may pause a factory.
const (
	Operator = "operator"
	Lead     = "lead"
)

// Pause tells when a pause began and who set it.
type Pause struct {
	Since time.Time `json:"since"`
	By    string    `json:"by"`
	// Factory names the factory of the lead that set the pause.
	Factory string `json:"factory,omitempty"`
	// Except names the factories that a pause of all factories leaves alone.
	Except []string `json:"except,omitempty"`
}

// Who names the setter of the pause for a text.
func (p Pause) Who() string {
	if p.By == Lead && p.Factory != "" {
		return "the lead of factory " + p.Factory
	}
	return p.By
}

// Lifts reports whether the setter of p may end or change the pause set.
func (p Pause) Lifts(set Pause) bool {
	return p.By == Operator || (set.By == Lead && set.Factory == p.Factory)
}

// Read returns the pause that applies to the factory name with the folder home, and reports whether there is one.
// When both files apply, the operator's pause wins over a lead's.
func Read(home, userHome, name string) (Pause, bool) {
	own, hasOwn := ReadOwn(home)
	all, hasAll := ReadAll(userHome)
	hasAll = hasAll && !slices.Contains(all.Except, name)
	if hasAll && (!hasOwn || (all.By == Operator && own.By != Operator)) {
		return all, true
	}
	return own, hasOwn
}

// ReadOwn returns the pause of the one factory with the folder home.
func ReadOwn(home string) (Pause, bool) { return read(filepath.Join(home, File)) }

// ReadAll returns the pause of all factories, with its exceptions.
func ReadAll(userHome string) (Pause, bool) { return read(allPath(userHome)) }

func allPath(userHome string) string { return filepath.Join(config.DefaultHome(userHome), AllFile) }

// read counts a file that sfy cannot read as a pause of the operator since the file's last change, so a lead cannot lift it.
func read(path string) (Pause, bool) {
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

func write(path string, p Pause) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return store.WriteFile(path, append(data, '\n'))
}

// Write pauses the factory with the folder home and returns the pause of its file.
// A pause that exists keeps its start, and a lead never replaces one.
func Write(home string, want Pause) (Pause, error) {
	// Only sfy up and sfy factory-folder create a factory folder.
	if _, err := os.Stat(home); err != nil {
		return Pause{}, err
	}
	p, paused := ReadOwn(home)
	if paused && (p.By == want.By || want.By == Lead) {
		return p, nil
	}
	if paused {
		want.Since = p.Since
	}
	return want, write(filepath.Join(home, File), want)
}

// WriteAll pauses all factories except those in want.Except. The new exceptions replace the old ones.
// A lead changes only a pause that the lead of its own factory set, because an exception lifts a pause.
func WriteAll(userHome string, want Pause) (Pause, error) {
	p, paused := ReadAll(userHome)
	if paused {
		if !want.Lifts(p) {
			return Pause{}, fmt.Errorf("a pause of all factories by %s exists, so only its setter or the operator may change it", p.Who())
		}
		want.Since = p.Since
	}
	if err := os.MkdirAll(config.DefaultHome(userHome), 0o700); err != nil {
		return Pause{}, err
	}
	return want, write(allPath(userHome), want)
}

// MayPauseOthers reports whether the lead of the factory with the folder home may pause other factories.
func MayPauseOthers(home string) bool {
	_, err := os.Lstat(filepath.Join(home, rightFile))
	return err == nil
}

// SetMayPauseOthers turns that right on or off.
func SetMayPauseOthers(home string, may bool) error {
	if !may {
		return remove(filepath.Join(home, rightFile))
	}
	return store.WriteFile(filepath.Join(home, rightFile), nil)
}

// Except adds the factory name to the exceptions of the pause of all factories. It does nothing when there is none.
func Except(userHome, name string) error {
	p, paused := ReadAll(userHome)
	if !paused || slices.Contains(p.Except, name) {
		return nil
	}
	p.Except = append(p.Except, name)
	return write(allPath(userHome), p)
}

// Remove ends the pause of one factory. It does nothing when there is none.
func Remove(home string) error { return remove(filepath.Join(home, File)) }

// RemoveAll ends the pause of all factories. It does nothing when there is none.
func RemoveAll(userHome string) error { return remove(allPath(userHome)) }

func remove(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
