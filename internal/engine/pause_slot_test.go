package engine_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/session"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// goneOn reports whether name got the go on text, as a message or as the first message of its resume.
func (v env) goneOn(t *testing.T, name string) bool {
	t.Helper()
	return len(v.bodies(t, name, goOn)) > 0 ||
		slices.ContainsFunc(v.resumes(), func(s session.Spec) bool { return s.Name == name && s.ResumePrompt == goOn })
}

func TestAResumeGivesSlotsOnlyWithinTheCapsInNumberOrder(t *testing.T) {
	// gone is true when the third worker dies. known is true when a tick records that before the pause.
	for _, c := range []struct {
		name                   string
		gone, known, escalated bool
	}{
		{name: "a running third worker"},
		{name: "a third worker that dies during the pause", gone: true},
		{name: "a third worker that was gone before the pause", gone: true, known: true},
		{name: "task resume of a gone third worker during the pause", gone: true, known: true, escalated: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := newEnv(t) // max_workers is 2.
			v.pausable()
			v.create(t, 1, 2, task.Working)
			v.create(t, 3, 1, task.Feedback)
			if c.known {
				v.l.dead = map[string]bool{"worker-t3": true}
				v.tick(t)
			}
			if c.escalated {
				mustOK(t, v.run("lead", "", "escalate", "", "t3", "wait"))
			}
			v.setPause(t, true)
			v.tick(t)
			v.l.dead = map[string]bool{"worker-t3": c.gone}
			if c.escalated {
				mustOK(t, v.run("lead", "", "task resume", "", "t3"))
			}
			v.setPause(t, false)
			v.clock.now = v.clock.now.Add(10 * time.Minute) // The restart line is due.
			v.tick(t)
			v.tick(t)

			if !v.goneOn(t, "worker-t1") || !v.goneOn(t, "worker-t2") {
				t.Fatal("the first two workers do not go on")
			}
			// The answer of task resume waits in the inbox, so only a resume or a typed text shows that t3 went on.
			resumed := func() bool {
				return slices.ContainsFunc(v.resumes(), func(s session.Spec) bool { return s.Name == "worker-t3" })
			}
			if resumed() || len(v.given("worker-t3")) != 0 || v.state(t, "t3").SlotWait.IsZero() {
				t.Fatalf("t3 went on above the cap: %+v", v.state(t, "t3"))
			}

			done := v.state(t, "t1")
			done.State, done.SlotWait = task.Done, time.Time{}
			mustSave(t, v, done)
			v.tick(t)
			v.tick(t)

			// The fake session stays gone after its resume, so only the slot wait counts.
			if !v.goneOn(t, "worker-t3") || resumed() != c.gone || !v.state(t, "t3").SlotWait.IsZero() {
				t.Fatalf("t3 did not go on: %+v", v.state(t, "t3"))
			}
			// A resumed session started anew, so only a running one gets the restart line.
			if got := strings.Join(v.given("worker-t3"), "\n"); !c.gone && !strings.Contains(got, "sfy restarted.") {
				t.Fatalf("worker-t3 got %q, want the restart line", got)
			}
		})
	}
}

func TestAnAnswerDuringAPauseWaitsForTheResume(t *testing.T) {
	v := newEnv(t)
	v.pausable()
	v.seed(t, task.Working, 0)
	v.setPause(t, true)
	v.tick(t)
	mustOK(t, v.run("worker-t1", "t1", "report blocked", "Which branch?"))
	mustOK(t, v.run("worker-t1", "t1", "hook turn-ended", ""))
	mustOK(t, v.run("lead", "", "send", "", "worker-t1", "Use main."))
	v.tick(t)

	entries, err := v.st.Parked("t1")
	if err != nil || len(entries) != 0 || v.state(t, "t1").HoldsSlot() || len(v.given("worker-t1")) != 0 {
		t.Fatalf("entries %+v, %v, task %+v, given %q", entries, err, v.state(t, "t1"), v.given("worker-t1"))
	}

	v.setPause(t, false)
	v.tick(t)

	if !v.state(t, "t1").HoldsSlot() || len(v.given("worker-t1")) == 0 || len(v.bodies(t, "worker-t1", "Use main.")) != 1 {
		t.Fatalf("task %+v, given %q", v.state(t, "t1"), v.given("worker-t1"))
	}
}

func TestACheckThatEndsDuringAPauseTakesNoSlot(t *testing.T) {
	v := newEnv(t)
	fc := v.seedChecked(t, task.Working, 0)
	v.pausable()
	mustOK(t, v.run("worker-t1", "t1", "report done", "x"))
	v.setPause(t, true)
	v.tick(t)

	fc.dones[0](engine.CheckResult{Err: errors.New("exit status 2")})

	if tk := v.state(t, "t1"); tk.HoldsSlot() {
		t.Fatalf("the task holds a slot: %+v", tk)
	}
}
