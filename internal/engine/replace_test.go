package engine_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/pause"
	"github.com/JacobJNilsson/simple-factory/internal/session"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// newStarts returns the specs that started a new conversation after the first skip starts.
func (v env) newStarts(skip int) []session.Spec {
	var out []session.Spec
	for _, s := range v.l.started[skip:] {
		if !s.Resume {
			out = append(out, s)
		}
	}
	return out
}

func TestFeedbackStartsANewWorkerForOneThatEndedWithoutAConversation(t *testing.T) {
	v := newWakeEnv(t, wakeAll)
	v.startedWorker(t)
	v.l.unrecorded = map[string]bool{"worker-t1": true}
	mustOK(t, v.run("lead", "", "send", "", "worker-t1", "An older note."))

	v.feedback(t, fix)

	starts := v.newStarts(1)
	if len(starts) != 1 || starts[0].Name != "worker-t1" {
		t.Fatalf("started %+v", v.l.started)
	}
	for _, want := range []string{"Do it.", fix, "An older note.", "hold its earlier work"} {
		if got := strings.Count(starts[0].Prompt, want); got != 1 {
			t.Errorf("first message holds %q %d times:\n%s", want, got, starts[0].Prompt)
		}
	}
	if got := v.workerBodies(t); len(got) != 0 {
		t.Errorf("the new worker would read these again: %q", got)
	}
	if tk := v.state(t, "t1"); tk.State != task.Working || tk.Gone != "" || len(tk.Pending) != 0 {
		t.Errorf("got %+v", tk)
	}
}

func TestFeedbackOnAGoneWorker(t *testing.T) {
	unrecorded := func(_ *testing.T, v env) { v.l.unrecorded = map[string]bool{"worker-t1": true} }
	for _, tc := range []struct {
		name  string
		wake  config.Wake
		state task.State
		setup func(*testing.T, env)
		// starts counts the new workers at once, and later those after end ran and a tick.
		starts, later int
		end           func(*testing.T, env)
	}{
		{name: "waking off", state: task.Working, starts: 1, later: 1},
		{name: "review with waking off", state: task.Review, starts: 1, later: 1},
		{name: "failed wake", wake: wakeAll, state: task.Feedback, starts: 1, later: 1, setup: func(t *testing.T, v env) {
			v.l.startErr = errors.New("no pane")
			mustOK(t, v.run("lead", "", "send", "", "worker-t1", "hello"))
			v.tick(t)
			v.l.startErr = nil
		}},
		{name: "can be resumed", wake: wakeAll, state: task.Working},
		{name: "still runs", state: task.Working, setup: func(_ *testing.T, v env) { v.l.dead = nil }},
		{name: "alive check fails", state: task.Working, setup: func(_ *testing.T, v env) {
			v.l.aliveErrOf = map[string]error{"worker-t1": errors.New("no answer")}
		}},
		{name: "no free slot", wake: wakeAll, state: task.Working, later: 1, setup: func(t *testing.T, v env) {
			unrecorded(t, v)
			v.create(t, 2, 1, task.Working)
			v.create(t, 3, 1, task.Working)
		}, end: func(t *testing.T, v env) {
			if got := v.state(t, "t1").SlotWait; got.IsZero() {
				t.Error("t1 has no slot wait")
			}
			v.setState(t, "t2", task.Done)
		}},
		{name: "paused factory", wake: wakeAll, state: task.Working, later: 1, setup: func(t *testing.T, v env) {
			unrecorded(t, v)
			v.e.SetPause(func() (pause.Pause, bool) { return pause.ReadOwn(v.home) })
			v.setPause(t, true)
			v.tick(t)
		}, end: func(t *testing.T, v env) { v.setPause(t, false) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := newWakeEnv(t, tc.wake)
			v.seed(t, tc.state, 1)
			v.l.dead = map[string]bool{"worker-t1": true}
			v.l.onStart = func(session.Spec) { v.l.dead = nil }
			if tc.setup != nil {
				tc.setup(t, v)
			}
			before := len(v.l.started)

			v.feedback(t, fix)

			if got := v.newStarts(before); len(got) != tc.starts {
				t.Fatalf("new workers %+v", got)
			}
			if tc.end != nil {
				tc.end(t, v)
			}
			v.tick(t)
			v.tick(t)
			got := v.newStarts(before)
			if len(got) != tc.later {
				t.Fatalf("new workers after a tick %+v", got)
			}
			if tc.later == 1 && strings.Count(got[0].Prompt, fix) != 1 {
				t.Errorf("first message:\n%s", got[0].Prompt)
			}
			// Without a new worker the text waits for the old one.
			if tc.later == 0 && len(v.workerBodies(t)) == 0 {
				t.Error("the feedback is not in the inbox")
			}
		})
	}
}
