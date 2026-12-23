package engine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/task"
)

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
