// A task that becomes done makes sfy tell the lead that notes.md has more than notes_max_lines lines, at most once an hour.
package engine_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// notesLimit replaces the engine with one that has the given notes_max_lines and reads a notes.md with the given text.
// An empty text writes no file.
func (v *env) notesLimit(t *testing.T, limit int, text string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "notes.md")
	if text != "" {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Config{ReviewRounds: 3, MaxWorkers: 2, ResendMinutes: 5, NotesMaxLines: limit}
	v.e = engine.New(v.st, v.l, v.ch, v.ws, cfg, v.clock)
	v.e.SetNotesFile(path)
}

// notesNotes returns the lead's unread messages about the length of notes.md.
func (v env) notesNotes(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, m := range v.inbox(t, "lead") {
		if m.From == "sfy" && strings.Contains(m.Body, "notes.md") {
			out = append(out, m.Body)
		}
	}
	return out
}

func TestCompleteTellsTheLeadOfNotesAboveTheLimit(t *testing.T) {
	const fourLines = "notes.md has 4 lines, more than the limit of 3. Rewrite it to fewer than 3 lines, as the notes rules of your prompt say. sfy never edits notes.md."
	for _, tt := range []struct {
		name  string
		limit int
		text  string
		want  []string
	}{
		{"above the limit", 3, "a\nb\nc\nd\n", []string{fourLines}},
		{"at the limit", 3, "a\nb\nc\n", nil},
		{"no final newline", 3, "a\nb\nc\nd", []string{fourLines}},
		{"no file", 3, "", nil},
		{"limit 0", 0, strings.Repeat("a\n", 10), nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			v := newEnv(t)
			v.notesLimit(t, tt.limit, tt.text)
			v.seed(t, task.Approved, 1)

			mustOK(t, v.run("lead", "", "task complete", "", "t1"))

			if got := v.notesNotes(t); !slices.Equal(got, tt.want) {
				t.Errorf("the lead got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTheNotesNoteComesAtMostOnceAnHour(t *testing.T) {
	v := newEnv(t)
	v.notesLimit(t, 3, "a\nb\nc\nd\n")
	v.create(t, 1, 3, task.Approved)

	mustOK(t, v.run("lead", "", "task complete", "", "t1"))
	v.clock.now = v.clock.now.Add(30 * time.Minute)
	mustOK(t, v.run("lead", "", "task complete", "", "t2"))

	if got := v.notesNotes(t); len(got) != 1 {
		t.Fatalf("after 30 minutes the lead got %q, want one note", got)
	}

	// 61 minutes after the first note, and 31 after the complete that sent none.
	v.clock.now = v.clock.now.Add(31 * time.Minute)
	mustOK(t, v.run("lead", "", "task complete", "", "t3"))

	if got := v.notesNotes(t); len(got) != 2 {
		t.Errorf("after 61 minutes the lead got %q, want a second note", got)
	}
}

func TestIntegrateTellsTheLeadOfNotesAboveTheLimit(t *testing.T) {
	v := newEnv(t)
	v.notesLimit(t, 3, "a\nb\nc\nd\n")
	v.approvedRepoTask(t)

	mustOK(t, v.run("lead", "", "task integrate", "", "t1"))

	if got := v.notesNotes(t); len(got) != 1 {
		t.Errorf("the lead got %q, want one note", got)
	}
}
