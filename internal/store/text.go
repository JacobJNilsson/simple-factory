package store

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Text is one unit of text that sfy gives a session, stored while sfy looks for a sign that it arrived.
// A give is one time that the text leaves sfy for the session.
type Text struct {
	// ID names the text among the texts of its session. The text of a stored message has the id of the message.
	ID string `json:"id"`
	// To is the agent whose session gets the text.
	To string `json:"to"`
	// Kind is "message" for a stored message, "note" for a plain note of sfy, or "typed" for the text of sfy lead type.
	Kind string `json:"kind"`
	Body string `json:"body"`
	// State is "held" until the session waits, or "queued" in the note file.
	// It is "given" after a give, and "lost" when no sign came after the last give.
	State string `json:"state"`
	// Sends counts the gives.
	Sends int `json:"sends"`
	// GivenAt is the time of the last give. It is zero before the first one.
	GivenAt time.Time `json:"given_at"`
	// WaitFrom is the start of the current wait for a sign that the text arrived. It is zero when no wait runs.
	WaitFrom time.Time `json:"wait_from"`
	// LostAt is when the text became lost. It is zero for any other text.
	LostAt  time.Time `json:"lost_at"`
	Created time.Time `json:"created"`
	// Private marks a text that the operator typed, so its body never goes to a log or a status.
	Private bool `json:"private"`
	// Repeat is true while the next give must say that the session may have the text already.
	Repeat bool `json:"repeat"`
	// Guarded marks a text that counts as delivered at its give, while sfy still looks for a sign that it arrived.
	Guarded bool `json:"guarded"`
}

func (f files) outbox(agent string) (string, error) {
	if !safeName.MatchString(agent) {
		return "", fmt.Errorf("store: invalid agent name %q", agent)
	}
	return filepath.Join(f.dir, "outbox", agent), nil
}

func textPath(dir, id string) (string, error) {
	if !safeName.MatchString(id) {
		return "", fmt.Errorf("store: invalid text id %q", id)
	}
	return filepath.Join(dir, id+".json"), nil
}

func (f files) Texts(agent string) ([]Text, error) {
	dir, err := f.outbox(agent)
	if err != nil {
		return nil, err
	}
	entries, err := readDir(dir)
	if err != nil {
		return nil, err
	}
	var out []Text
	for _, e := range entries {
		// A name with a leading dot is a temporary file of writeFile.
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		// DropTexts may remove a file after this call read the folder.
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var t Text
		if err := json.Unmarshal(raw, &t); err != nil {
			return nil, fmt.Errorf("store: text %s: %w", e.Name(), err)
		}
		out = append(out, t)
	}
	slices.SortFunc(out, func(a, b Text) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
}

func (f files) SaveText(t Text) error {
	dir, err := f.outbox(t.To)
	if err != nil {
		return err
	}
	path, err := textPath(dir, t.ID)
	if err != nil {
		return err
	}
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	return writeFile(path, b)
}

func (f files) DropTexts(agent string, ids []string) error {
	dir, err := f.outbox(agent)
	if err != nil {
		return err
	}
	for _, id := range ids {
		path, err := textPath(dir, id)
		if err != nil {
			return err
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}
