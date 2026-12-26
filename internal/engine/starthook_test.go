package engine_test

// The start hook may hold a ready queued task back before its first worker starts. A hook that fails holds nothing back.

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/engine/slots"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// fakeStartHook answers each question with answer and keeps the questions.
type fakeStartHook struct {
	answer func(q engine.StartQuestion, deadline time.Time) (bool, error)
	asked  []engine.StartQuestion
}

func (h *fakeStartHook) Ask(q engine.StartQuestion, deadline time.Time) (bool, error) {
	h.asked = append(h.asked, q)
	return h.answer(q, deadline)
}

func TestATaskThatTheStartHookHoldsBackLetsTheNextStartAndShowsNoWait(t *testing.T) {
	v := newEnv(t)
	machine := &fakeMachineSlots{others: map[string]int{"web": 2}}
	v.withMachine(2, 3, machine)
	hook := &fakeStartHook{answer: func(q engine.StartQuestion, _ time.Time) (bool, error) { return q.Task != "t1", nil }}
	v.e.SetStartHook(hook)
	v.create(t, 1, 2, task.Queued)

	v.tick(t)
	// t2 now fills the machine, so only the hold keeps t1 from a machine wait.
	v.tick(t)

	if got := v.state(t, "t1").State; got != task.Queued {
		t.Fatalf("t1 is %s, want queued", got)
	}
	if got := v.state(t, "t2").State; got != task.Working {
		t.Fatalf("t2 is %s, want working", got)
	}
	want := []engine.StartQuestion{{Task: "t1", Active: 2, Max: 3}, {Task: "t2", Active: 2, Max: 3}}
	if !slices.Equal(want, hook.asked) {
		t.Fatalf("asked %+v, want %+v", hook.asked, want)
	}
	if slices.ContainsFunc(machine.shown, func(w *slots.Wait) bool { return w != nil }) {
		t.Fatalf("shown waits = %v, want only nil", machine.shown)
	}
}

func TestSfyAsksTheStartHookAgain10SecondsAfterAWait(t *testing.T) {
	v := newEnv(t)
	hook := &fakeStartHook{answer: func(engine.StartQuestion, time.Time) (bool, error) { return false, nil }}
	v.e.SetStartHook(hook)
	v.create(t, 1, 1, task.Queued)
	asked := v.clock.now

	v.tick(t)
	v.clock.now = asked.Add(9 * time.Second)
	v.tick(t)

	if n, got := len(hook.asked), v.state(t, "t1").State; n != 1 || got != task.Queued {
		t.Fatalf("%d calls and t1 is %s after 9 seconds, want 1 call and queued", n, got)
	}

	v.clock.now = asked.Add(10 * time.Second)
	v.tick(t)

	if n := len(hook.asked); n != 2 {
		t.Fatalf("%d calls after 10 seconds, want 2", n)
	}
}

func TestAFailedStartHookStartsTheTaskAndIsLoggedOnceAMinute(t *testing.T) {
	v := newEnv(t)
	// The failed start keeps t1 queued, so the second tick asks the hook again.
	v.l.startErr = errors.New("no pane")
	// The false answer shows that the error alone decides.
	v.e.SetStartHook(&fakeStartHook{answer: func(engine.StartQuestion, time.Time) (bool, error) { return false, errors.New("exit status 1") }})
	v.create(t, 1, 1, task.Queued)
	lines := v.logLines()

	first := v.e.Tick()
	second := v.e.Tick()

	// The errors of the failed starts show that sfy tried to start t1.
	if first == nil || second == nil {
		t.Fatalf("Tick = %v, then %v, want the failed start", first, second)
	}
	log := strings.Join(lines(), "\n")
	if n := strings.Count(log, "start hook"); n != 1 {
		t.Fatalf("%d log lines about the hook, want 1: %s", n, log)
	}
}

func TestTheStartHookCallsOfOneTickShareOneBudget(t *testing.T) {
	v := newEnv(t)
	v.withMachine(2, 6, &fakeMachineSlots{})
	// The one call takes all the time that the tick has for calls.
	hook := &fakeStartHook{answer: func(_ engine.StartQuestion, deadline time.Time) (bool, error) {
		time.Sleep(time.Until(deadline))
		return false, nil
	}}
	v.e.SetStartHook(hook)
	v.create(t, 1, 3, task.Queued)

	v.tick(t)

	if n := len(hook.asked); n != 1 {
		t.Fatalf("%d calls, want 1", n)
	}
	for _, id := range []string{"t2", "t3"} {
		if got := v.state(t, id).State; got != task.Working {
			t.Errorf("%s is %s, want working", id, got)
		}
	}
}
