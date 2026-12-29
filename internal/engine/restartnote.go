package engine

import (
	"errors"
	"slices"
	"strings"

	"github.com/JacobJNilsson/simple-factory/internal/engine/delivery"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

// joinRestartNotes adds to kept each sentence of note that it lacks. Both hold one sentence per line.
// It drops the sentence that the definition did not change, because it can be false for two restarts together.
func joinRestartNotes(kept, note string) string {
	if kept == "" {
		return note
	}
	lines := strings.Split(kept, "\n")
	for _, line := range strings.Split(note, "\n") {
		if !slices.Contains(lines, line) {
			lines = append(lines, line)
		}
	}
	lines = slices.DeleteFunc(lines, func(line string) bool { return line == protocol.NoDefinitionChange })
	return strings.Join(lines, "\n")
}

// giveRestartNote gives the lead the restart note as one line, because a multiplexer sends a new line as Enter.
// It drops the kept note first, so a failed removal cannot send the note at every tick.
func (e *Engine) giveRestartNote(note string) (delivery.Outcome, error) {
	if err := e.st.SetRestartNote(""); err != nil {
		return delivery.Given, err
	}
	return e.notes.Note(protocol.Lead, strings.ReplaceAll(note, "\n", " "))
}

// sendKeptRestartNote gives the lead the note that a pause kept. A failed send keeps it for the next tick.
func (e *Engine) sendKeptRestartNote() error {
	if _, paused := e.paused(); paused {
		return nil
	}
	note, err := e.st.RestartNote()
	if err != nil || note == "" {
		return err
	}
	if _, err := e.giveRestartNote(note); err != nil {
		return errors.Join(err, e.st.SetRestartNote(note))
	}
	return nil
}
