package engine_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
)

const workerAtDialog = "The session worker-t1 of task t1 runs, but it has not begun its first turn. It may stand at a dialog."

// firstTurnNotes returns the bodies of the lead's messages that say a session has not begun its first turn.
func (v env) firstTurnNotes(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, m := range v.inbox(t, "lead") {
		if strings.Contains(m.Body, "first turn") {
			out = append(out, m.Body)
		}
	}
	return out
}

// startWorker has the engine start the session worker-t1.
func (v env) startWorker(t *testing.T) {
	t.Helper()
	v.queue(t, 1)
	v.tick(t)
}

// tickAfter moves the clock on by d and ticks.
func (v env) tickAfter(t *testing.T, d time.Duration) {
	t.Helper()
	v.clock.now = v.clock.now.Add(d)
	v.tick(t)
}

func TestTheLeadHearsOnceOfASessionWithoutAFirstTurn(t *testing.T) {
	v := newEnv(t)
	v.startWorker(t)

	v.tickAfter(t, 3*time.Minute-time.Second)
	if got := v.firstTurnNotes(t); len(got) != 0 {
		t.Fatalf("before 3 minutes the lead got %q", got)
	}
	v.tickAfter(t, time.Second)
	v.tickAfter(t, time.Hour)

	if got := v.firstTurnNotes(t); !slices.Equal(got, []string{workerAtDialog}) {
		t.Fatalf("the lead got %q", got)
	}
}

func TestAHookReportEndsTheWaitForTheFirstTurn(t *testing.T) {
	for _, report := range []string{"hook busy", "hook working", "hook turn-ended", "hook idle", "hook permission"} {
		t.Run(report, func(t *testing.T) {
			v := newEnv(t)
			v.startWorker(t)

			v.run("worker-t1", "t1", report, "")
			v.tickAfter(t, 3*time.Minute)

			if got := v.firstTurnNotes(t); len(got) != 0 {
				t.Fatalf("the lead got %q", got)
			}
		})
	}
}

func TestAGoneSessionGetsNoFirstTurnNote(t *testing.T) {
	v := newEnv(t)
	v.startWorker(t)
	v.l.dead = map[string]bool{"worker-t1": true}

	v.tickAfter(t, 3*time.Minute)

	if gone, first := v.goneNotes(t), v.firstTurnNotes(t); len(gone) != 1 || len(first) != 0 {
		t.Fatalf("the lead got %q and %q", gone, first)
	}
}

func TestAWakeWaitsForTheFirstTurnAnew(t *testing.T) {
	v := newWakeEnv(t, wakeAll)
	v.startWorker(t)
	v.tickAfter(t, 3*time.Minute)
	v.l.dead = map[string]bool{"worker-t1": true}
	mustOK(t, v.run("lead", "", "send", "", "worker-t1", "hello"))
	v.tickAfter(t, time.Minute)
	v.l.dead = nil

	v.tickAfter(t, 3*time.Minute)

	if got := v.firstTurnNotes(t); !slices.Equal(got, []string{workerAtDialog, workerAtDialog}) {
		t.Fatalf("the lead got %q", got)
	}
}

func TestARestartedEngineWaitsForNoFirstTurn(t *testing.T) {
	v := newEnv(t)
	v.startWorker(t)
	v.e = engine.New(v.st, v.l, v.ch, v.ws, config.Config{MaxWorkers: 2}, v.clock)

	v.tickAfter(t, 3*time.Minute)

	if got := v.firstTurnNotes(t); len(got) != 0 {
		t.Fatalf("the lead got %q", got)
	}
}
