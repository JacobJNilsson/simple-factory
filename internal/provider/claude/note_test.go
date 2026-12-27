package claude_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/provider/claude"
)

func notePath(t *testing.T) string {
	t.Helper()
	path, ok := claude.NotePath(t.TempDir(), "worker-t1")
	if !ok {
		t.Fatal("NotePath refused a valid name")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// drainEntries empties the note file at path and returns its entries.
func drainEntries(path string) ([]claude.Entry, error) {
	var entries []claude.Entry
	err := claude.DrainNote(path, func(got []claude.Entry) error {
		entries = got
		return nil
	})
	return entries, err
}

// drain returns the texts of the drained entries, separated by blank lines.
func drain(path string) (string, error) {
	entries, err := drainEntries(path)
	texts := make([]string, 0, len(entries))
	for _, e := range entries {
		texts = append(texts, e.Text)
	}
	return strings.Join(texts, "\n\n"), err
}

// hooksRan makes the session start hook run for worker-t1, as Claude Code does at the start of a session.
func hooksRan(t *testing.T, home string) {
	t.Helper()
	path, _ := claude.NotePath(home, "worker-t1")
	if _, err := claude.WatchNote(path, "", ""); err != nil {
		t.Fatal(err)
	}
}

func TestNotePathLivesInTheSessionFolder(t *testing.T) {
	got, ok := claude.NotePath("/home/sfy", "worker-t1")

	if !ok || got != "/home/sfy/sessions/worker-t1/note.md" {
		t.Fatalf("got %q, %v", got, ok)
	}
}

func TestNotePathRefusesAnUnsafeName(t *testing.T) {
	if _, ok := claude.NotePath("/home/sfy", "../x"); ok {
		t.Fatal("NotePath accepted a path in the name")
	}
}

func TestSeveralNotesBeforeADrainArriveTogether(t *testing.T) {
	path := notePath(t)
	for _, n := range []string{"first", "second\n"} {
		if err := claude.AppendNote(path, "", n); err != nil {
			t.Fatal(err)
		}
	}

	got, err := drain(path)

	if err != nil || got != "first\n\nsecond" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestDrainKeepsTheNoteFileInPlace(t *testing.T) {
	path := notePath(t)
	if err := claude.AppendNote(path, "", "once"); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := drain(path); err != nil {
		t.Fatal(err)
	}

	again, err := drain(path)

	if err != nil || again != "" {
		t.Fatalf("second drain returned %q, %v", again, err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatalf("the note file is gone: %v", err)
	}
	if after.Size() != 0 || !os.SameFile(before, after) {
		t.Fatalf("size %d, same file %v", after.Size(), os.SameFile(before, after))
	}
	if entries, _ := filepath.Glob(path + "*"); len(entries) != 2 {
		t.Fatalf("files left behind: %v", entries)
	}
}

func TestDrainWithoutAFileReturnsNothing(t *testing.T) {
	got, err := drain(notePath(t))

	if err != nil || got != "" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestDrainKeepsTheNoteOfAnEarlierFailedDrain(t *testing.T) {
	path := notePath(t)
	if err := os.WriteFile(path+".taken", []byte("old\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := claude.AppendNote(path, "", "new"); err != nil {
		t.Fatal(err)
	}

	got, err := drain(path)

	if err != nil || got != "old\n\nnew" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestNoNoteIsLostWhenWrittenDuringDrains(t *testing.T) {
	path := notePath(t)
	const total = 200
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range total {
			if err := claude.AppendNote(path, "", fmt.Sprintf("note-%03d", i)); err != nil {
				t.Error(err)
			}
		}
	}()
	var drained strings.Builder
	for range 50 {
		got, err := drain(path)
		if err != nil {
			t.Fatal(err)
		}
		drained.WriteString(got + "\n")
	}
	wg.Wait()
	last, err := drain(path)
	if err != nil {
		t.Fatal(err)
	}
	drained.WriteString(last)

	for i := range total {
		want := fmt.Sprintf("note-%03d", i)
		if n := strings.Count(drained.String(), want); n != 1 {
			t.Fatalf("%s arrived %d times", want, n)
		}
	}
}

func TestDeliverAppendsToTheNoteFileOfASessionWhoseHooksRan(t *testing.T) {
	p, home := setup(t, bin)
	command(t, p, worker())
	hooksRan(t, home)

	ok, err := p.Deliver("worker-t1", "From main:\nPlease rebase.", "")
	if err != nil || !ok {
		t.Fatalf("ok %v, err %v", ok, err)
	}

	path, _ := claude.NotePath(home, "worker-t1")
	got, err := drain(path)
	if err != nil || got != "From main:\nPlease rebase." {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestANoteEntryKeepsItsID(t *testing.T) {
	p, home := setup(t, bin)
	command(t, p, worker())
	hooksRan(t, home)

	ok, err := p.DeliverNote("worker-t1", "Go on.", "n1")
	if err != nil || !ok {
		t.Fatalf("ok %v, err %v", ok, err)
	}

	path, _ := claude.NotePath(home, "worker-t1")
	got, err := drainEntries(path)
	want := []claude.Entry{{ID: "n1", Text: "Go on.", Note: true}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestCommandRemovesTheNoteOfAnEarlierSessionWithTheSameName(t *testing.T) {
	p, home := setup(t, bin)
	command(t, p, worker())
	hooksRan(t, home)
	if ok, err := p.Deliver("worker-t1", "old note", ""); err != nil || !ok {
		t.Fatalf("ok %v, err %v", ok, err)
	}
	path, _ := claude.NotePath(home, "worker-t1")
	_, err := claude.WatchNote(path, "", "/home/example/1.jsonl")
	if err != nil {
		t.Fatalf("WatchNote: %s", err)
	}

	command(t, p, worker())

	for _, f := range []string{path, path + ".lock", filepath.Join(filepath.Dir(path), "transcript-path")} {
		if _, err := os.Stat(f); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s survived the session start: %v", f, err)
		}
	}
}

func TestDeliverDeclinesASessionStartedWithOldSettings(t *testing.T) {
	p, home := setup(t, bin)
	// An older sfy wrote the settings without the note hooks, so no SessionStart hook ever ran.
	path, _ := claude.NotePath(home, "lead")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), "settings.json"), []byte(`{"hooks":{"Stop":[]}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	ok, err := p.Deliver("lead", "hi", "")

	if err != nil || ok {
		t.Fatalf("ok %v, err %v", ok, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("Deliver wrote a note file: %v", err)
	}
}

func TestANewStartMustProveItsHooksAgain(t *testing.T) {
	p, home := setup(t, bin)
	command(t, p, worker())
	hooksRan(t, home)

	command(t, p, worker())

	if ok, err := p.Deliver("worker-t1", "hi", ""); err != nil || ok {
		t.Fatalf("ok %v, err %v", ok, err)
	}
}

func TestReadyReportsOnlyAHookOfTheCurrentStart(t *testing.T) {
	p, home := setup(t, bin)
	command(t, p, worker())
	hooksRan(t, home)

	command(t, p, worker())

	if p.Ready("worker-t1") {
		t.Fatal("Ready is true before the hook of the new start ran")
	}
	hooksRan(t, home)
	if !p.Ready("worker-t1") {
		t.Fatal("Ready is false after the hook ran")
	}
}

func TestAMessageEntryKeepsItsIDAndStaysApartFromAPlainNote(t *testing.T) {
	path := notePath(t)
	for _, e := range []claude.Entry{{ID: "m1", Text: "From main:\none"}, {Text: "plain"}} {
		if err := claude.AppendNote(path, e.ID, e.Text); err != nil {
			t.Fatal(err)
		}
	}

	got, err := drainEntries(path)

	want := []claude.Entry{{ID: "m1", Text: "From main:\none"}, {Text: "plain"}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestAppendingAMessageThatTheFileHoldsAddsNothing(t *testing.T) {
	path := notePath(t)
	for range 3 {
		if err := claude.AppendNote(path, "m1", "From main:\none"); err != nil {
			t.Fatal(err)
		}
	}

	got, err := drainEntries(path)

	if want := []claude.Entry{{ID: "m1", Text: "From main:\none"}}; err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestAppendNoteKeepsHeaderLinesInABody(t *testing.T) {
	for name, body := range map[string]string{
		"message header line":      "first\n<!-- sfy-message 999 -->\nsecond",
		"note header line":         "first\n<!-- sfy-note -->\nsecond",
		"line that starts escaped": "first\n\\<!-- sfy-note -->\nsecond",
		"header line at the end":   "first\n<!-- sfy-note -->",
	} {
		t.Run(name, func(t *testing.T) {
			path := notePath(t)
			err := claude.AppendNote(path, "m1", body)
			if err != nil {
				t.Fatalf("AppendNote: %s", err)
			}

			got, err := drainEntries(path)
			if err != nil {
				t.Fatalf("DrainNote: %s", err)
			}

			want := []claude.Entry{{ID: "m1", Text: body}}
			if !slices.Equal(got, want) {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestANoteFileFromAnOlderSfyCountsAsOnePlainNote(t *testing.T) {
	path := notePath(t)
	if err := os.WriteFile(path, []byte("Task t1 is approved.\n\nTask t2 is blocked.\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := drainEntries(path)

	if err != nil || len(got) != 1 || got[0].ID != "" || got[0].Text != "Task t1 is approved.\n\nTask t2 is blocked." {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestStuckTextOfASessionWithoutHooksIsDrainedWithoutItsMessages(t *testing.T) {
	p, home := setup(t, bin)
	path, _ := claude.NotePath(home, "lead")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	// A note entry has an id, and sfy inbox must still show it.
	if err := os.WriteFile(path, []byte("<!-- sfy-note n1 -->\nTask t1 is approved.\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := claude.AppendNote(path, "m1", "From worker-t1:\nblocked"); err != nil {
		t.Fatal(err)
	}
	if !p.Stuck("lead") {
		t.Fatal("the text does not count as stuck")
	}

	got, err := p.Drain("lead")

	if err != nil || got != "Task t1 is approved." {
		t.Fatalf("got %q, %v", got, err)
	}
	if p.Stuck("lead") {
		t.Fatal("the text stayed stuck after the drain")
	}
}

func TestDrainOfAnAgentWithoutASessionFolderReturnsNothing(t *testing.T) {
	p, _ := setup(t, bin)

	got, err := p.Drain("lead")

	if err != nil || got != "" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestDrainLeavesTheNotesOfASessionWithHooksToTheHook(t *testing.T) {
	p, home := setup(t, bin)
	command(t, p, worker())
	hooksRan(t, home)
	path, _ := claude.NotePath(home, "worker-t1")
	if err := claude.AppendNote(path, "", "hi"); err != nil {
		t.Fatal(err)
	}

	got, err := p.Drain("worker-t1")

	if err != nil || got != "" {
		t.Fatalf("got %q, %v", got, err)
	}
	if left, _ := drain(path); left != "hi" {
		t.Fatalf("the note was taken: %q", left)
	}
}

func TestTextForASessionWithHooksIsNotStuck(t *testing.T) {
	p, home := setup(t, bin)
	command(t, p, worker())
	hooksRan(t, home)
	path, _ := claude.NotePath(home, "worker-t1")
	if err := claude.AppendNote(path, "", "hi"); err != nil {
		t.Fatal(err)
	}

	if p.Stuck("worker-t1") {
		t.Fatal("a session with working hooks has no stuck text")
	}
}

func TestDeliveredTextIsPendingUntilTheHookDrainsIt(t *testing.T) {
	p, home := setup(t, bin)
	command(t, p, worker())
	hooksRan(t, home)
	path, _ := claude.NotePath(home, "worker-t1")
	if err := claude.AppendNote(path, "m1", "From lead:\nhi"); err != nil {
		t.Fatal(err)
	}
	if !p.Pending("worker-t1") {
		t.Fatal("the delivered text does not count as pending")
	}

	if _, err := drainEntries(path); err != nil {
		t.Fatal(err)
	}

	if p.Pending("worker-t1") {
		t.Fatal("the text stayed pending after the drain")
	}
}

func TestDeliverDeclinesASessionThatSfyDidNotSetUp(t *testing.T) {
	p, home := setup(t, bin)

	ok, err := p.Deliver("lead", "hi", "")

	if err != nil || ok {
		t.Fatalf("ok %v, err %v", ok, err)
	}
	if _, err := os.Stat(filepath.Join(home, "sessions")); !os.IsNotExist(err) {
		t.Fatalf("Deliver created files: %v", err)
	}
}

func TestDeliverDeclinesAnUnsafeSessionName(t *testing.T) {
	p, _ := setup(t, bin)

	if ok, err := p.Deliver("../worker-t1", "hi", ""); err != nil || ok {
		t.Fatalf("ok %v, err %v", ok, err)
	}
}

func TestWatchNoteNamesTheFileInTheSessionStartOutput(t *testing.T) {
	path := notePath(t)

	out, err := claude.WatchNote(path, "", "")

	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Output struct {
			Event string   `json:"hookEventName"`
			Paths []string `json:"watchPaths"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%q: %v", out, err)
	}
	if got.Output.Event != "SessionStart" || len(got.Output.Paths) != 1 || got.Output.Paths[0] != path {
		t.Fatalf("got %+v", got)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the watched file does not exist: %v", err)
	}
}

func TestWatchNoteNamesTheCwdChangedEvent(t *testing.T) {
	path := notePath(t)

	out, err := claude.WatchNote(path, "CwdChanged", "")

	if err != nil || !strings.Contains(out, `"hookEventName":"CwdChanged"`) || !strings.Contains(out, `"watchPaths":["`+path+`"]`) {
		t.Fatalf("%q: %v", out, err)
	}
}

func TestSessionSettingsWatchTheNoteFileAndWakeOnAChange(t *testing.T) {
	p, home := setup(t, bin)
	command(t, p, worker())

	s := readSettings(t, home, "worker-t1")

	if got := hookOf(t, s, "SessionStart").Command; got != bin+" hook note-watch" {
		t.Errorf("SessionStart runs %q", got)
	}
	if got := hookOf(t, s, "CwdChanged").Command; got != bin+" hook note-watch" {
		t.Errorf("CwdChanged runs %q", got)
	}
	change := hookOf(t, s, "FileChanged")
	if change.Command != bin+" hook note" || !change.AsyncRewake {
		t.Errorf("FileChanged hook %+v", change)
	}
	if got := s.Hooks["FileChanged"][0].Matcher; got != "" {
		t.Errorf("FileChanged matcher %q", got)
	}
}

func TestLeadSettingsHaveTheNoteHooksToo(t *testing.T) {
	p, home := setup(t, bin)
	command(t, p, leadSpec())

	s := readSettings(t, home, "lead")

	if !hookOf(t, s, "FileChanged").AsyncRewake || hookOf(t, s, "SessionStart").Command == "" || hookOf(t, s, "CwdChanged").Command == "" {
		t.Fatalf("hooks %+v", s.Hooks)
	}
}
