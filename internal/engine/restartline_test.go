package engine_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

const waitsLine = "sfy restarted. Your task t1 waits for you."

// Each test builds a fresh engine, so it has heard no hook, as after sfy restart.

func TestARestartedEngineTypesTheStoredTextOnceToASilentAgentThatItsTaskWaitsFor(t *testing.T) {
	failed := func(st store.Store) error { return st.AddVerdict("t1", 1, false, "Tests fail.") }
	cases := []struct {
		name   string
		state  task.State
		record []func(store.Store) error
		want   string
	}{
		{
			name: "worker after a failed review", state: task.Feedback, record: []func(store.Store) error{failed},
			want: "worker-t1: " + waitsLine + "\n\nReview round 1 of task t1 failed. Fix the result, then run sfy report done.\n\nTests fail.",
		},
		{
			name: "worker after feedback", state: task.Feedback,
			record: []func(store.Store) error{failed, func(st store.Store) error { return st.AddFeedback("t1", 1, "Keep it small.") }},
			want:   "worker-t1: " + waitsLine + "\n\nFeedback on task t1. Address it, then run sfy report done.\n\nKeep it small.",
		},
		{name: "worker with no stored text", state: task.Feedback, want: "worker-t1: " + waitsLine},
		{name: "reviewer of a review", state: task.Review, want: "review-t1-1: " + waitsLine + " Go on with the review."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := newEnv(t)
			v.seed(t, c.state, 1)
			for _, record := range c.record {
				err := record(v.st)
				if err != nil {
					t.Fatalf("record: %s", err)
				}
			}

			v.clock.now = v.clock.now.Add(5*time.Minute - time.Second)
			v.tick(t)
			if len(v.l.sent) != 0 {
				t.Fatalf("typed %q before resend_minutes ended", v.l.sent)
			}
			v.clock.now = v.clock.now.Add(time.Second)
			v.tick(t)
			v.clock.now = v.clock.now.Add(time.Hour)
			v.tick(t)

			if want := []string{c.want}; !slices.Equal(v.l.sent, want) {
				t.Fatalf("typed %q, want %q", v.l.sent, want)
			}
		})
	}
}

// The retry goes only to a task that is unchanged since the restart. A changed task has had its own message.
func TestAFailedRestartLineIsTypedAtTheNextTick(t *testing.T) {
	cases := []struct {
		name     string
		state    task.State
		feedback bool
		want     []string
	}{
		{name: "unchanged task", state: task.Feedback, want: []string{"worker-t1: " + waitsLine}},
		{name: "review that got feedback since", state: task.Review, feedback: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := newEnv(t)
			v.seed(t, c.state, 1)
			v.l.sendErr = errors.New("pane refused")
			v.clock.now = v.clock.now.Add(5 * time.Minute)
			err := v.e.Tick()
			if err == nil {
				t.Fatal("Tick hides the failed send")
			}
			v.l.sendErr = nil
			if c.feedback {
				mustOK(t, v.run("lead", "", "task feedback", "Keep it small.", "t1"))
			}

			v.tick(t)
			v.tick(t)

			if !slices.Equal(v.l.sent, c.want) {
				t.Fatalf("typed %q, want %q", v.l.sent, c.want)
			}
		})
	}
}

func TestARestartedEngineTypesNoLineToAWorkerThatSentAHook(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Feedback, 1)
	mustOK(t, v.run("worker-t1", "t1", "hook busy", ""))

	v.clock.now = v.clock.now.Add(5 * time.Minute)
	v.tick(t)

	if len(v.l.sent) != 0 {
		t.Fatalf("typed %q", v.l.sent)
	}
}
