package engine

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"
)

// notesNoteEvery is the shortest time between two notes about a long notes.md, so a run of finished tasks sends one note.
const notesNoteEvery = time.Hour

// noteLongNotes tells the lead when notes.md has more than notes_max_lines lines.
// A failure only goes to the log, so it never fails the command that finished a task.
func (e *Engine) noteLongNotes() {
	if e.notesFile == "" || e.cfg.NotesMaxLines == 0 || e.c.Now().Sub(e.notesNoted) < notesNoteEvery {
		return
	}
	text, err := os.ReadFile(e.notesFile)
	if errors.Is(err, fs.ErrNotExist) {
		// A layer that replaces the lead-memory part may keep no notes.md.
		return
	}
	if err != nil {
		e.logf("counting the lines of notes.md failed: %v", err)
		return
	}
	lines := bytes.Count(text, []byte("\n"))
	if len(text) > 0 && !bytes.HasSuffix(text, []byte("\n")) {
		lines++
	}
	limit := e.cfg.NotesMaxLines
	if lines <= limit {
		return
	}
	note := fmt.Sprintf("notes.md has %d lines, more than the limit of %d. Rewrite it to fewer than %d lines, as the notes rules of your prompt say. sfy never edits notes.md.", lines, limit, limit)
	if err := e.message("lead", "sfy", note); err != nil {
		e.logf("telling the lead that notes.md is too long failed: %v", err)
		return
	}
	e.notesNoted = e.c.Now()
}
