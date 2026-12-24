package claude_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/arrival"
	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/provider"
	"github.com/JacobJNilsson/simple-factory/internal/provider/claude"
)

const (
	conversation = "11111111-2222-4333-8444-555555555555"
	marked       = `{"type":"user","message":{"content":"[sfy-id 1]"}}` + "\n"
)

// runHooks does what the note hooks of worker-t1 do, age ago, for a session with the transcript at path.
func runHooks(t *testing.T, home, path string, age time.Duration) {
	t.Helper()
	note, _ := claude.NotePath(home, "worker-t1")
	_, err := claude.WatchNote(note, "SessionStart", path)
	if err != nil {
		t.Fatalf("WatchNote: %s", err)
	}
	then := time.Now().Add(-age)
	err = os.Chtimes(filepath.Join(filepath.Dir(note), "hooks-ready"), then, then)
	if err != nil {
		t.Fatalf("Chtimes: %s", err)
	}
}

func TestSigns(t *testing.T) {
	arrived := arrival.Sign{State: arrival.Arrived}
	notYet := arrival.Sign{State: arrival.NotYet}
	noTranscript := arrival.Sign{State: arrival.CannotTell, Why: "no transcript"}
	tests := []struct {
		name string
		// arrange gets the adapter, the factory folder and a path for a transcript, which holds no file yet.
		arrange func(t *testing.T, p provider.Provider, home, path string)
		want    arrival.Sign
	}{
		{name: "mark in a given record", want: arrived, arrange: func(t *testing.T, _ provider.Provider, home, path string) {
			writeFile(t, path, marked)
			runHooks(t, home, path, time.Minute)
		}},
		{name: "SessionStart hook did not run", want: arrival.Sign{State: arrival.NotYet, Hold: true}, arrange: func(t *testing.T, _ provider.Provider, home, _ string) {
			writeFile(t, filepath.Join(home, "sessions", "worker-t1", "conversation-id"), conversation+"\n")
		}},
		{name: "no file 1 minute after the hook", want: notYet, arrange: func(t *testing.T, _ provider.Provider, home, path string) {
			writeFile(t, filepath.Join(home, "sessions", "worker-t1", "conversation-id"), conversation+"\n")
			runHooks(t, home, path, time.Minute)
		}},
		{name: "no file 11 minutes after the hook", want: noTranscript, arrange: func(t *testing.T, _ provider.Provider, home, path string) {
			runHooks(t, home, path, 11*time.Minute)
		}},
		{name: "no path and no conversation id", want: noTranscript, arrange: func(t *testing.T, _ provider.Provider, home, _ string) {
			writeFile(t, filepath.Join(home, "sessions", "worker-t1", "conversation-id"), "")
			runHooks(t, home, "", time.Minute)
		}},
		{name: "path changed", want: arrived, arrange: func(t *testing.T, p provider.Provider, home, path string) {
			writeFile(t, path, marked)
			runHooks(t, home, path, time.Minute)
			p.Signs("worker-t1", []string{"1"})
			runHooks(t, home, path+".new", time.Minute)
		}},
		{name: "found by the conversation id", want: arrived, arrange: func(t *testing.T, _ provider.Provider, home, _ string) {
			writeFile(t, filepath.Join(home, "sessions", "worker-t1", "conversation-id"), conversation+"\n")
			writeFile(t, filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "projects", "work", conversation+".jsonl"), marked)
			runHooks(t, home, "", time.Minute)
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
			home := t.TempDir()
			err := os.MkdirAll(filepath.Join(home, "sessions", "worker-t1"), 0o700)
			if err != nil {
				t.Fatalf("MkdirAll: %s", err)
			}
			p := claude.New(config.Config{}, home, bin, nil)
			tc.arrange(t, p, home, filepath.Join(t.TempDir(), "transcript.jsonl"))

			signs := p.Signs("worker-t1", []string{"1"})
			can, why := p.CanTell("worker-t1")

			if len(signs) != 1 || signs[0] != tc.want {
				t.Errorf("signs %+v, want %+v", signs, tc.want)
			}
			if can != (tc.want.State != arrival.CannotTell) || why != tc.want.Why {
				t.Errorf("can tell %v %q", can, why)
			}
		})
	}
}
