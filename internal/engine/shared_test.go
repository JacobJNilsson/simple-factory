package engine_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/process"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// write makes a file in dir for the lead to share and returns its path.
func write(t *testing.T, dir, name, data string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTaskShareCopiesTheFilesLogsThemAndTellsTheWorker(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 1)
	var log strings.Builder
	v.e.SetLog(&log)
	from := t.TempDir()
	a, b := write(t, from, "a.md", "five\n"), write(t, from, "b.md", "two")
	shared := filepath.Join(v.home, "tasks", "t1", "shared")

	ans := v.run("lead", "", "task share", "", "t1", a, b)
	mustOK(t, ans)

	copyA, copyB := filepath.Join(shared, "a.md"), filepath.Join(shared, "b.md")
	if want := copyA + "\n" + copyB; ans.Text != want {
		t.Errorf("answer %q, want %q", ans.Text, want)
	}
	for path, want := range map[string]string{copyA: "five\n", copyB: "two"} {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != want {
			t.Errorf("%s holds %q, %v, want %q", path, data, err, want)
		}
	}
	messages := v.inbox(t, "worker-t1")
	want := "The lead shared files with task t1. Read them with the Read tool: " + copyA + ", " + copyB + "."
	if len(messages) != 1 || messages[0].Body != want {
		t.Errorf("messages %+v, want one with %q", messages, want)
	}
	logged := log.String()
	if want := "2026-11-15T12:00:00Z shared 2 files with t1: a.md (5 bytes), b.md (3 bytes)\n"; logged != want {
		t.Errorf("log %q, want %q", logged, want)
	}
}

func TestTaskShareTellsOnlyTheSessionsThatRunOrCanResume(t *testing.T) {
	tests := []struct {
		name             string
		state, before    task.State
		pushing, started bool
		worker, reviewer int
	}{
		{name: "queued", state: task.Queued},
		{name: "feedback", state: task.Feedback, started: true, worker: 1},
		{name: "review", state: task.Review, started: true, worker: 1, reviewer: 1},
		{name: "review that waits for a push", state: task.Review, pushing: true, started: true, worker: 1},
		{name: "escalated from working", state: task.Escalated, before: task.Working, started: true, worker: 1},
		{name: "escalated from review", state: task.Escalated, before: task.Review, started: true, worker: 1, reviewer: 1},
		{name: "escalated from a push wait", state: task.Escalated, before: task.Review, pushing: true, started: true, worker: 1},
		{name: "escalated before a start", state: task.Escalated, before: task.Queued},
		{name: "held", state: task.Held, started: true},
		{name: "done", state: task.Done},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := newEnv(t)
			tk := task.Task{ID: "t1", Title: "Title", Description: "Do it.", Goal: "Done.", Source: "lead", Round: 1,
				State: tc.state, Before: tc.before, Pushing: tc.pushing}
			if tc.started {
				tk.Dir = "/work/t1"
			}
			err := v.st.Create(tk)
			if err != nil {
				t.Fatal(err)
			}

			mustOK(t, v.run("lead", "", "task share", "", "t1", write(t, t.TempDir(), "a.md", "five\n")))

			_, err = os.Stat(filepath.Join(v.home, "tasks", "t1", "shared", "a.md"))
			if err != nil {
				t.Error(err)
			}
			toWorker := v.inbox(t, "worker-t1")
			toReviewer := v.inbox(t, "review-t1-1")
			if w, r := len(toWorker), len(toReviewer); w != tc.worker || r != tc.reviewer {
				t.Errorf("the worker got %d messages and the reviewer %d, want %d and %d", w, r, tc.worker, tc.reviewer)
			}
		})
	}
}

func TestASecondShareOfANameReplacesTheCopy(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 1)
	from := t.TempDir()
	mustOK(t, v.run("lead", "", "task share", "", "t1", write(t, from, "a.md", "old")))

	mustOK(t, v.run("lead", "", "task share", "", "t1", write(t, from, "a.md", "new")))

	data, err := os.ReadFile(filepath.Join(v.home, "tasks", "t1", "shared", "a.md"))
	if err != nil || string(data) != "new" {
		t.Errorf("the copy holds %q, %v, want new", data, err)
	}
}

func TestTaskShareRefusesAFileThatOneAgentMayNotReadAndCopiesNothing(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 1)
	from, hidden := t.TempDir(), t.TempDir()
	p := process.Default()
	agent := p.Agents["worker"]
	agent.Permissions.DenyRead = &[]string{hidden}
	p.Agents["worker"] = agent
	v.e.SetProcess(p)
	good, refused := write(t, from, "a.md", "five\n"), write(t, hidden, "b.md", "two")

	ans := v.run("lead", "", "task share", "", "t1", good, refused)

	mustFail(t, ans, refused+": workers may not read "+hidden)
	_, err := os.Stat(filepath.Join(v.home, "tasks", "t1", "shared"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the shared folder: %v, want none", err)
	}
	got := v.inbox(t, "worker-t1")
	if len(got) != 0 {
		t.Errorf("the worker got %+v", got)
	}
}

func TestTaskShowListsTheSharedFiles(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Queued, 0)
	mustOK(t, v.run("lead", "", "task share", "", "t1", write(t, t.TempDir(), "a.md", "five\n")))

	ans := v.run("lead", "", "task show", "", "t1")

	want := "\nShared: " + filepath.Join(v.home, "tasks", "t1", "shared", "a.md") + " (5 bytes)\n"
	if !strings.Contains(ans.Text, want) {
		t.Errorf("task show %q does not hold %q", ans.Text, want)
	}
}

func TestTheStartPromptListsTheSharedFiles(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Queued, 0)
	shared := filepath.Join(v.home, "tasks", "t1", "shared")
	report := filepath.Join(shared, "report.md")
	err := os.MkdirAll(shared, 0o700)
	if err != nil {
		t.Fatal(err)
	}
	err = os.WriteFile(report, []byte("five\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	v.tick(t)

	got := v.l.started[0]
	want := "\n\nThe lead shared these files for this task. Read them with the Read tool:\n- " + report + " (5 bytes)"
	if !strings.HasSuffix(got.Prompt, want) {
		t.Errorf("prompt %q does not end with %q", got.Prompt, want)
	}
	if got.SharedDir != shared {
		t.Errorf("SharedDir = %q, want %q", got.SharedDir, shared)
	}
}

func TestTheStartPromptOfATaskWithNoSharedFilesNamesNone(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Queued, 0)

	v.tick(t)

	if got := v.l.started[0].Prompt; strings.Contains(got, "shared") {
		t.Errorf("prompt %q names shared files", got)
	}
}
