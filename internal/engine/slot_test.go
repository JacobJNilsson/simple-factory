package engine_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/engine/slots"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// oneSlot replaces the engine with one that has one worker slot and the given queue_wait_note.
func (v *env) oneSlot(wait time.Duration) {
	cfg := config.Config{ReviewRounds: 3, MaxWorkers: 1, ResendMinutes: 5, QueueWaitNote: wait}
	v.e = engine.New(v.st, v.l, v.ch, v.ws, cfg, v.clock)
}

// slotNotes returns the lead's messages that say a queued task waits for a slot.
func (v env) slotNotes(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, m := range v.inbox(t, "lead") {
		if strings.Contains(m.Body, "for a worker slot") {
			out = append(out, m.Body)
		}
	}
	return out
}

// after moves the clock on and ticks.
func (v env) after(t *testing.T, d time.Duration) {
	t.Helper()
	v.clock.now = v.clock.now.Add(d)
	v.tick(t)
}

// blockedFirst queues t1 and t2, starts the worker of t1, and lets it report blocked and end its turn.
// It then ticks, so t2 takes the slot that the blocked worker freed, and it forgets the notes that sfy typed.
func (v env) blockedFirst(t *testing.T) {
	t.Helper()
	mustOK(t, v.run("lead", "", "task new", taskFile))
	mustOK(t, v.run("lead", "", "task new", taskFile))
	v.tick(t)
	mustOK(t, v.run("worker-t1", "t1", "report blocked", "Which branch?"))
	mustOK(t, v.run("worker-t1", "t1", "hook turn-ended", ""))
	v.tick(t)
	v.l.sent = nil
}

// pushingFirst runs t1 to a passed review, so it waits for its worker to push and holds no slot.
// It then adds the queued task t2 and ticks once, so t2 takes the slot.
func (v env) pushingFirst(t *testing.T) {
	t.Helper()
	v.firstReview(t)
	mustOK(t, v.run("review-t1-1", "t1", "verdict pass", "Looks right."))
	if err := v.st.Create(task.Task{ID: "t2", Title: "Title", Description: "Do it.", Goal: "Done.", State: task.Queued, Source: "lead", Updated: v.clock.now}); err != nil {
		t.Fatal(err)
	}
	v.tick(t)
}

// twoWorkingThenQueued adds the working tasks t1 and t2, then queued tasks from t3 on, and ticks once.
// The tests of max_workers_machine use it to fill the machine with running work.
func (v env) twoWorkingThenQueued(t *testing.T, queued int) {
	t.Helper()
	v.create(t, 1, 2, task.Working)
	v.create(t, 3, queued, task.Queued)
	v.tick(t)
}

// The worker of t1 waits for an answer or for a push, so the queued t2 takes the one slot and the lead gets no slot note.
func TestAWaitingWorkerFreesItsSlot(t *testing.T) {
	tests := []struct {
		name  string
		setup func(env, *testing.T)
	}{
		{"blocked", env.blockedFirst},
		{"pushing", env.pushingFirst},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newEnv(t)
			v.oneSlot(10 * time.Minute)
			tt.setup(v, t)

			v.after(t, 10*time.Minute)

			if got := v.state(t, "t2").State; got != task.Working {
				t.Errorf("t2 is %s, want working", got)
			}
			if got := v.slotNotes(t); len(got) != 0 {
				t.Errorf("the lead got %q", got)
			}
		})
	}
}

func TestABlockedWorkerFreesItsSlotAfterSfyRestarts(t *testing.T) {
	v := newEnv(t)
	v.oneSlot(0)
	mustOK(t, v.run("lead", "", "task new", taskFile))
	mustOK(t, v.run("lead", "", "task new", taskFile))
	v.tick(t)
	mustOK(t, v.run("worker-t1", "t1", "report blocked", "Which branch?"))

	v.oneSlot(0)
	v.tick(t)

	if got := v.state(t, "t2").State; got != task.Working {
		t.Errorf("t2 is %s, want working", got)
	}
}

func TestAnAnswerWithoutAFreeSlotWaits(t *testing.T) {
	for _, answer := range []func(v env) string{
		func(v env) string { return v.run("lead", "", "send", "Use main.", "worker-t1").Error },
		func(v env) string { return v.run("lead", "", "task feedback", "Use main.", "t1").Error },
	} {
		v := newEnv(t)
		v.oneSlot(0)
		v.blockedFirst(t)

		if err := answer(v); err != "" {
			t.Fatal(err)
		}

		if tk := v.state(t, "t1"); !tk.SlotWait.Equal(v.clock.now) || tk.Blocked != (task.Block{}) {
			t.Errorf("t1 waits since %v with the block %+v", tk.SlotWait, tk.Blocked)
		}
		if len(v.inbox(t, "worker-t1")) != 1 || len(v.l.sent) != 0 {
			t.Errorf("worker-t1 has %d unread messages, and sfy typed %q", len(v.inbox(t, "worker-t1")), v.l.sent)
		}
	}
}

func TestAnAnswerArrivesWhenTheTaskHasASlot(t *testing.T) {
	tests := []struct {
		name string
		// slots is max_workers. With one slot, t2 holds it when the lead answers.
		slots int
		// free runs after the answer.
		free func(env, *testing.T)
	}{
		{"at once while a slot is free", 2, func(env, *testing.T) {}},
		{"on the tick after the slot frees", 1, func(v env, t *testing.T) {
			v.setState(t, "t2", task.Done)
			v.tick(t)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newEnv(t)
			v.e = engine.New(v.st, v.l, v.ch, v.ws, config.Config{ReviewRounds: 3, MaxWorkers: tt.slots, ResendMinutes: 5}, v.clock)
			v.blockedFirst(t)

			mustOK(t, v.run("lead", "", "send", "Use main.", "worker-t1"))
			tt.free(v, t)

			if tk := v.state(t, "t1"); !tk.SlotWait.IsZero() {
				t.Errorf("t1 waits since %v", tk.SlotWait)
			}
			if want := []string{"worker-t1: " + note}; !slices.Equal(v.l.sent, want) {
				t.Errorf("sfy typed %q, want %q", v.l.sent, want)
			}
		})
	}
}

func TestABlockedReviewerKeepsTheSlot(t *testing.T) {
	v := newEnv(t)
	v.oneSlot(0)
	v.firstReview(t)
	v.create(t, 2, 1, task.Queued)

	mustOK(t, v.run("review-t1-1", "t1", "report blocked", "Which branch?"))
	v.tick(t)

	if got := v.state(t, "t2").State; got != task.Queued {
		t.Errorf("t2 is %s, want queued", got)
	}
}

func TestABlockedWorkerThatReportsDoneGoesOnWithoutASlotWait(t *testing.T) {
	v := newEnv(t)
	v.oneSlot(0)
	v.blockedFirst(t)

	mustOK(t, v.run("worker-t1", "t1", "report done", "Committed."))

	if tk := v.state(t, "t1"); tk.State != task.Review || !tk.SlotWait.IsZero() || tk.Blocked != (task.Block{}) {
		t.Errorf("t1 is %s, waits since %v and has the block %+v", tk.State, tk.SlotWait, tk.Blocked)
	}
}

func TestFeedbackWhileTheWorkerPushesWaitsForAFreeSlot(t *testing.T) {
	v := newEnv(t)
	v.oneSlot(0)
	v.pushingFirst(t)
	v.l.sent = nil

	v.feedback(t, "One more thing.")

	if tk := v.state(t, "t1"); tk.State != task.Feedback || !tk.SlotWait.Equal(v.clock.now) {
		t.Errorf("t1 is %s with the slot wait %v", tk.State, tk.SlotWait)
	}
	unread := slices.ContainsFunc(v.workerBodies(t), func(b string) bool { return strings.Contains(b, "One more thing.") })
	if !unread || len(v.l.sent) != 0 {
		t.Errorf("worker-t1 has the feedback unread: %v, and sfy typed %q", unread, v.l.sent)
	}
	if r := v.resumes(); len(r) != 1 {
		t.Errorf("resumes %+v, want only the one at the pass", r)
	}
}

func TestNoNoteWithoutASlotWaiterOrAFullMachine(t *testing.T) {
	v := newEnv(t)
	v.oneSlot(10 * time.Minute)
	mustOK(t, v.run("lead", "", "task new", taskFile))
	mustOK(t, v.run("lead", "", "task new", taskFile))
	v.tick(t)

	v.after(t, 10*time.Minute)

	if got := v.slotNotes(t); len(got) != 0 {
		t.Fatalf("the lead got %q", got)
	}
}

func TestAQueueWaitNoteOfZeroSendsNoNote(t *testing.T) {
	v := newEnv(t)
	v.oneSlot(0)
	v.escalatedWorkers(t, 2, "t1")
	mustOK(t, v.run("lead", "", "task resume", "", "t1"))
	v.create(t, 3, 1, task.Queued)

	v.after(t, time.Hour)

	if got := v.slotNotes(t); len(got) != 0 {
		t.Fatalf("the lead got %q", got)
	}
}

func TestALeadHearsOnceWhenAQueuedTaskWaitsForAMachineSlot(t *testing.T) {
	v := newEnv(t)
	v.withMachine(3, 6, &fakeMachineSlots{others: map[string]int{"web": 3, "idle": 0, "api": 1}})
	v.twoWorkingThenQueued(t, 1)

	v.after(t, 10*time.Minute)
	v.after(t, 10*time.Minute)

	want := []string{"Task t3 has waited 10 minutes for a worker slot. This machine has 6 active tasks and max_workers_machine is 6. This factory has 2, api has 1, and web has 3."}
	if got := v.slotNotes(t); !slices.Equal(got, want) {
		t.Errorf("the lead got %q, want %q", got, want)
	}
}

func TestAQueueWaitNoteOfZeroSendsNoMachineSlotNote(t *testing.T) {
	v := newEnv(t)
	v.withMachineWait(0, 3, 6, &fakeMachineSlots{others: map[string]int{"web": 4}})
	v.twoWorkingThenQueued(t, 1)

	v.after(t, time.Hour)

	if got := v.slotNotes(t); len(got) != 0 {
		t.Errorf("the lead got %q", got)
	}
}

func TestAFreeMachineSlotEndsTheWait(t *testing.T) {
	v := newEnv(t)
	m := &fakeMachineSlots{others: map[string]int{"web": 4}}
	v.withMachine(3, 6, m)
	v.twoWorkingThenQueued(t, 1)
	v.after(t, 5*time.Minute)

	// A slot frees for one tick, and the start in that tick fails.
	m.others["web"] = 3
	v.l.startErr = errors.New("no pane")
	_ = v.e.Tick()
	m.others["web"] = 4
	v.l.startErr = nil
	v.tick(t)

	v.after(t, 9*time.Minute)
	if got := v.slotNotes(t); len(got) != 0 {
		t.Fatalf("the lead got %q after a new wait of 9 minutes", got)
	}
	v.after(t, time.Minute)
	if got := v.slotNotes(t); len(got) != 1 || !strings.HasPrefix(got[0], "Task t3 has waited 10 minutes") {
		t.Errorf("the lead got %q, want one note that t3 waited 10 minutes", got)
	}
}

func TestAStartedTaskGetsNoMachineSlotNote(t *testing.T) {
	v := newEnv(t)
	m := &fakeMachineSlots{others: map[string]int{"web": 4}}
	v.withMachine(4, 6, m)
	v.twoWorkingThenQueued(t, 2)
	v.after(t, 5*time.Minute)

	// t3 takes the slot that web frees, so the machine stays full for t4.
	m.others["web"] = 3
	v.after(t, 5*time.Minute)

	want := []string{"Task t4 has waited 10 minutes for a worker slot. This machine has 6 active tasks and max_workers_machine is 6. This factory has 3, and web has 3."}
	if got := v.slotNotes(t); !slices.Equal(got, want) {
		t.Errorf("the lead got %q, want %q", got, want)
	}
}

func TestAQueuedTaskThatWaitsForADependencyGetsNoSlotNote(t *testing.T) {
	v := newEnv(t)
	v.oneSlot(10 * time.Minute)
	v.pushingFirst(t)
	if err := v.st.Create(task.Task{ID: "t3", Title: "Title", Description: "Do it.", Goal: "Done.", State: task.Queued, Source: "lead", After: []string{"t2"}}); err != nil {
		t.Fatal(err)
	}
	v.tick(t)

	v.after(t, 10*time.Minute)

	for _, n := range v.slotNotes(t) {
		if strings.Contains(n, "Task t3 has waited") {
			t.Fatalf("the lead got %q", n)
		}
	}
}

// waitLine is what sfy task resume prints for task t1 when it finds no free slot.
const waitLine = "Task t1 waits for a free worker slot. It goes on when one frees."

// escalatedWorkers adds the working tasks t1 to t<n>, lets each worker wait for input, then escalates the tasks in ids.
func (v env) escalatedWorkers(t *testing.T, n int, ids ...string) {
	t.Helper()
	v.create(t, 1, n, task.Working)
	for i := 1; i <= n; i++ {
		id := fmt.Sprintf("t%d", i)
		mustOK(t, v.run("worker-"+id, id, "report progress", "", "half"))
		mustOK(t, v.run("worker-"+id, id, "hook turn-ended", ""))
	}
	for _, id := range ids {
		mustOK(t, v.run("lead", "", "escalate", "", id, "stuck"))
	}
	v.l.sent = nil
}

func TestAResumeWithoutAFreeSlotWaits(t *testing.T) {
	v := newEnv(t)
	v.oneSlot(0)
	v.escalatedWorkers(t, 2, "t1")

	a := v.run("lead", "", "task resume", "", "t1")

	mustOK(t, a)
	if a.Text != waitLine {
		t.Errorf("resume printed %q, want %q", a.Text, waitLine)
	}
	if tk := v.state(t, "t1"); tk.State != task.Working || !tk.SlotWait.Equal(v.clock.now) {
		t.Errorf("t1 is %s with the slot wait %v", tk.State, tk.SlotWait)
	}
	if len(v.inbox(t, "worker-t1")) != 1 || len(v.l.sent) != 0 {
		t.Errorf("worker-t1 has %d unread messages, and sfy typed %q", len(v.inbox(t, "worker-t1")), v.l.sent)
	}
}

func TestAWaiterGoesOnBeforeAQueuedTask(t *testing.T) {
	v := newEnv(t)
	v.oneSlot(0)
	v.escalatedWorkers(t, 2, "t1")
	v.create(t, 3, 1, task.Queued)
	mustOK(t, v.run("lead", "", "task resume", "", "t1"))

	v.setState(t, "t2", task.Done)
	v.tick(t)

	if tk := v.state(t, "t1"); !tk.SlotWait.IsZero() {
		t.Errorf("t1 still waits since %v", tk.SlotWait)
	}
	if got := v.state(t, "t3").State; got != task.Queued {
		t.Errorf("t3 is %s, want queued", got)
	}
	if want := []string{"worker-t1: " + note}; !slices.Equal(v.l.sent, want) {
		t.Errorf("sfy typed %q, want %q", v.l.sent, want)
	}
}

func TestTheOlderSlotWaitGoesOnFirst(t *testing.T) {
	v := newEnv(t)
	v.oneSlot(0)
	v.escalatedWorkers(t, 3, "t1", "t2")
	mustOK(t, v.run("lead", "", "task resume", "", "t2"))
	v.clock.now = v.clock.now.Add(time.Minute)
	mustOK(t, v.run("lead", "", "task resume", "", "t1"))

	v.setState(t, "t3", task.Done)
	v.tick(t)

	if v.state(t, "t1").SlotWait.IsZero() || !v.state(t, "t2").SlotWait.IsZero() {
		t.Errorf("t1 waits since %v and t2 since %v, want only t1 to wait", v.state(t, "t1").SlotWait, v.state(t, "t2").SlotWait)
	}
}

func TestASlotNoteNamesATaskThatWaitsToGoOn(t *testing.T) {
	v := newEnv(t)
	v.oneSlot(10 * time.Minute)
	v.escalatedWorkers(t, 2, "t1")
	mustOK(t, v.run("lead", "", "task resume", "", "t1"))
	v.create(t, 3, 1, task.Queued)
	v.tick(t)

	v.after(t, 10*time.Minute)

	want := []string{"Task t3 has waited 10 minutes for a worker slot. Task t1 has waited 10 minutes for a slot to go on."}
	if got := v.slotNotes(t); !slices.Equal(got, want) {
		t.Errorf("the lead got %q, want %q", got, want)
	}
}

func TestAResumeBelowTheCapsTakesASlot(t *testing.T) {
	v := newEnv(t)
	v.escalatedWorkers(t, 1, "t1")

	a := v.run("lead", "", "task resume", "", "t1")

	mustOK(t, a)
	if a.Text != "" || !v.state(t, "t1").SlotWait.IsZero() {
		t.Errorf("resume printed %q, and t1 waits since %v", a.Text, v.state(t, "t1").SlotWait)
	}
	if want := []string{"worker-t1: " + note}; !slices.Equal(v.l.sent, want) {
		t.Errorf("sfy typed %q, want %q", v.l.sent, want)
	}
}

func TestAResumeLeavesAFreeSlotToAWaitingFactoryWithFewerTasks(t *testing.T) {
	v := newEnv(t)
	v.withMachine(3, 6, &fakeMachineSlots{others: map[string]int{"web": 1}, waits: map[string]slots.Wait{"web": {MachineCap: 6}}})
	v.escalatedWorkers(t, 3, "t1")

	a := v.run("lead", "", "task resume", "", "t1")

	mustOK(t, a)
	if a.Text != waitLine || v.state(t, "t1").SlotWait.IsZero() {
		t.Errorf("resume printed %q, and t1 waits since %v", a.Text, v.state(t, "t1").SlotWait)
	}
}

func TestAWaitingFactoryWithFewerTasksGetsTheFreeSlotFirst(t *testing.T) {
	v := newEnv(t)
	m := &fakeMachineSlots{others: map[string]int{"web": 1}, waits: map[string]slots.Wait{"web": {MachineCap: 6}}}
	v.withMachine(3, 6, m)
	v.twoWorkingThenQueued(t, 1)

	v.after(t, 10*time.Minute)

	if got := v.state(t, "t3").State; got != task.Queued {
		t.Errorf("t3 is %s, want queued", got)
	}
	want := []string{"Task t3 has waited 10 minutes for a worker slot. This machine has 3 active tasks and max_workers_machine is 6. This factory has 2, and web has 1. The free slot goes to web first."}
	if got := v.slotNotes(t); !slices.Equal(got, want) {
		t.Errorf("the lead got %q, want %q", got, want)
	}

	m.waits = nil
	v.after(t, 2*time.Second)

	if got := v.state(t, "t3").State; got != task.Working {
		t.Errorf("t3 is %s after web stopped waiting, want working", got)
	}
}

func TestAResumeWaitsWhileAnotherFactoryHoldsTheMachineClaim(t *testing.T) {
	v := newEnv(t)
	v.withMachine(3, 6, &fakeMachineSlots{busy: true})
	v.escalatedWorkers(t, 1, "t1")

	a := v.run("lead", "", "task resume", "", "t1")

	mustOK(t, a)
	if a.Text != waitLine || v.state(t, "t1").SlotWait.IsZero() {
		t.Errorf("resume printed %q, and t1 waits since %v", a.Text, v.state(t, "t1").SlotWait)
	}
}
