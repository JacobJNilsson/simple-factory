package engine_test

// The tests in this file check queued_at, the time at which a task entered the state queued.
// The task keeps it for as long as it stays queued, and loses it when it leaves.

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/pause"
	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// queuedTask gives an env with t1, which the lead created at the returned time, and moves the clock one hour on.
func queuedTask(t *testing.T) (env, time.Time) {
	t.Helper()
	v := newEnv(t)
	created := v.clock.now
	mustOK(t, v.run("lead", "", "task new", taskFile))
	v.clock.now = created.Add(time.Hour)
	return v, created
}

func TestAQueuedTaskKeepsItsQueueTime(t *testing.T) {
	tests := []struct {
		name string
		act  func(v env)
	}{
		{"through feedback", func(v env) { v.run("lead", "", "task feedback", "Keep it small.", "t1") }},
		{"through an edit", func(v env) { v.run("lead", "", "task edit", strings.Replace(taskFile, "Done.", "Better.", 1), "t1") }},
		// sfy refuses the message, since a queued task has no worker.
		{"through a message to its worker", func(v env) { v.run("lead", "", "send", "Keep it small.", "worker-t1") }},
		{"through a pause", func(v env) {
			v.e.SetPause(func() (pause.Pause, bool) { return pause.ReadOwn(v.home) })
			_, _ = pause.Write(v.home, pause.Pause{Since: v.clock.now, By: pause.Lead, Factory: "web"})
			_ = v.e.Tick()
		}},
		{"through a failed worker start", func(v env) {
			v.l.startErr = errors.New("no pane")
			_ = v.e.Tick()
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, created := queuedTask(t)

			tt.act(v)
			got, err := store.Files(v.home).Task("t1")

			if err != nil {
				t.Fatal(err)
			}
			if got.State != task.Queued || !got.QueuedAt.Equal(created) {
				t.Fatalf("got %s queued at %s, want queued at %s", got.State, got.QueuedAt, created)
			}
		})
	}
}

func TestATaskGetsANewQueueTimeWhenItIsQueuedAgain(t *testing.T) {
	v, _ := queuedTask(t)

	v.tick(t)
	working := v.state(t, "t1")
	mustOK(t, v.run("lead", "", "task cancel", "", "t1"))
	mustOK(t, v.run("lead", "", "task feedback", "Try again.", "t1"))
	reopened := v.state(t, "t1")

	if working.State != task.Working || !working.QueuedAt.IsZero() {
		t.Fatalf("got %s queued at %s, want working with no queue time", working.State, working.QueuedAt)
	}
	if reopened.State != task.Queued || !reopened.QueuedAt.Equal(v.clock.now) {
		t.Fatalf("got %s queued at %s, want queued at %s", reopened.State, reopened.QueuedAt, v.clock.now)
	}
}
