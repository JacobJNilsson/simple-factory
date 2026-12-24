package engine_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// The lead gets one slot note for the whole queue of the factory.
// Only a new blocked agent in a slot, or a new wait after an empty queue, gives one more.

// fullMachine returns a machine that the other factory web fills once this factory has two active tasks.
func fullMachine() *fakeMachineSlots {
	return &fakeMachineSlots{others: map[string]int{"web": 4}}
}

// blockReviewer moves the working task t1 to review and lets its reviewer report blocked.
func (v env) blockReviewer(t *testing.T) {
	t.Helper()
	mustOK(t, v.run("worker-t1", "t1", "report done", "Committed."))
	mustOK(t, v.run("review-t1-1", "t1", "report blocked", "Which branch?"))
}

const firstNote = "Task t3 has waited 10 minutes for a worker slot. " +
	"This machine has 6 active tasks and max_workers_machine is 6. This factory has 2, and web has 4."

func TestTasksThatBecomeDueApartGiveOneNote(t *testing.T) {
	v := newEnv(t)
	v.withMachine(3, 6, fullMachine())
	v.twoWorkingThenQueued(t, 1)

	for i := 4; i <= 14; i++ {
		v.create(t, i, 1, task.Queued)
		v.after(t, 2*time.Minute)
	}
	v.after(t, 30*time.Minute)

	want := []string{"6 tasks wait for a worker slot. Task t3 is first and has waited 10 minutes. " +
		"This machine has 6 active tasks and max_workers_machine is 6. This factory has 2, and web has 4."}
	if got := v.slotNotes(t); !slices.Equal(got, want) {
		t.Errorf("the lead got %q, want %q", got, want)
	}
}

func TestANewBlockedAgentInASlotGivesOneMoreNote(t *testing.T) {
	v := newEnv(t)
	v.withMachine(3, 6, fullMachine())
	v.twoWorkingThenQueued(t, 1)
	v.after(t, 10*time.Minute)

	v.blockReviewer(t)
	v.tick(t)
	v.after(t, time.Hour)

	want := []string{firstNote, firstNote + " A blocked agent holds a slot in task t1."}
	if got := v.slotNotes(t); !slices.Equal(got, want) {
		t.Errorf("the lead got %q, want %q", got, want)
	}
}

func TestABlockedAgentThatAsksAgainGivesOneMoreNote(t *testing.T) {
	v := newEnv(t)
	v.withMachine(3, 6, fullMachine())
	v.twoWorkingThenQueued(t, 1)
	v.after(t, 10*time.Minute)
	v.blockReviewer(t)
	v.after(t, time.Minute)

	mustOK(t, v.run("lead", "", "send", "Use main.", "review-t1-1"))
	v.after(t, time.Minute)
	mustOK(t, v.run("review-t1-1", "t1", "report blocked", "Which tag?"))
	v.after(t, time.Minute)

	if got := v.slotNotes(t); len(got) != 3 {
		t.Errorf("the lead got %q, want the first note and one for each block", got)
	}
}

// Every slot of max_workers is taken and no task waits to go on, so only the blocked reviewer lets the note through.
func TestABlockedAgentInASlotReachesTheLeadUnderMaxWorkers(t *testing.T) {
	v := newEnv(t)
	v.oneSlot(10 * time.Minute)
	v.create(t, 1, 1, task.Working)
	v.blockReviewer(t)
	v.create(t, 2, 1, task.Queued)
	v.tick(t)

	v.after(t, 10*time.Minute)

	want := []string{"Task t2 has waited 10 minutes for a worker slot. A blocked agent holds a slot in task t1."}
	if got := v.slotNotes(t); !slices.Equal(got, want) {
		t.Errorf("the lead got %q, want %q", got, want)
	}
}

// The queue has one note whether the old process sent it or not.
func TestARestartKeepsOneNoteForTheQueue(t *testing.T) {
	tests := []struct {
		name   string
		before time.Duration
		// down is the time that passes after the last tick of the old process.
		down time.Duration
	}{
		{"the queue was due", 10 * time.Minute, 0},
		{"the queue was not due", 5 * time.Minute, 0},
		{"the old process sent no note", 5 * time.Minute, 5 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newEnv(t)
			m := fullMachine()
			v.withMachine(3, 6, m)
			v.twoWorkingThenQueued(t, 1)
			v.after(t, tt.before)
			v.clock.now = v.clock.now.Add(tt.down)

			v.withMachine(3, 6, m)
			v.tick(t)
			v.after(t, time.Hour)

			if got := v.slotNotes(t); len(got) != 1 {
				t.Errorf("the lead got %q, want one note", got)
			}
		})
	}
}

// A folder in the place of queue-note.json makes each read and save of the queue note fail.
func TestAQueueNoteThatCannotBeStoredIsStillSentOnce(t *testing.T) {
	v := newEnv(t)
	v.withMachine(3, 6, fullMachine())
	var log strings.Builder
	v.e.SetLog(&log)
	if err := os.Mkdir(filepath.Join(v.home, "queue-note.json"), 0o700); err != nil {
		t.Fatalf("Mkdir: %s", err)
	}

	v.twoWorkingThenQueued(t, 1)
	v.after(t, 10*time.Minute)
	v.after(t, time.Hour)

	want := []string{firstNote}
	if got := v.slotNotes(t); !slices.Equal(got, want) {
		t.Errorf("the lead got %q, want %q", got, want)
	}
	for _, line := range []string{"cannot read the queue note", "cannot save the queue note"} {
		if !strings.Contains(log.String(), line) {
			t.Errorf("the log lacks %q:\n%s", line, log.String())
		}
	}
}

// The old process noted the queue of t3. t3 leaves it and t4 joins before the new process looks.
func TestAQueueThatIsNewAfterARestartGetsANote(t *testing.T) {
	v := newEnv(t)
	m := fullMachine()
	v.withMachine(3, 6, m)
	v.twoWorkingThenQueued(t, 1)
	v.after(t, 10*time.Minute)
	mustOK(t, v.run("lead", "", "task cancel", "", "t3"))
	v.create(t, 4, 1, task.Queued)

	v.withMachine(3, 6, m)
	v.tick(t)
	v.after(t, 10*time.Minute)

	want := []string{firstNote, "Task t4 has waited 10 minutes for a worker slot. " +
		"This machine has 6 active tasks and max_workers_machine is 6. This factory has 2, and web has 4."}
	if got := v.slotNotes(t); !slices.Equal(got, want) {
		t.Errorf("the lead got %q, want %q", got, want)
	}
}

// The stored record names a task that does not wait, so a later restart must not find it.
func TestADiscardedQueueNoteLeavesTheStore(t *testing.T) {
	v := newEnv(t)
	if err := v.st.SaveQueueNote(store.QueueNote{Sent: true, First: "t9"}); err != nil {
		t.Fatalf("SaveQueueNote: %s", err)
	}

	v.tick(t)

	got, err := v.st.QueueNote()
	if err != nil {
		t.Fatalf("QueueNote: %s", err)
	}
	if got.Sent {
		t.Errorf("the store holds %+v, want the zero record", got)
	}
}

func TestABlockedAgentThatWasNotedBeforeARestartGivesNoNote(t *testing.T) {
	v := newEnv(t)
	m := fullMachine()
	v.withMachine(3, 6, m)
	v.twoWorkingThenQueued(t, 1)
	v.blockReviewer(t)
	v.after(t, 10*time.Minute)

	v.withMachine(3, 6, m)
	// The clock moves on, so a second note would not take the id of the first one.
	v.after(t, time.Minute)

	want := []string{firstNote + " A blocked agent holds a slot in task t1."}
	if got := v.slotNotes(t); !slices.Equal(got, want) {
		t.Errorf("the lead got %q, want %q", got, want)
	}
}

func TestANewBlockedAgentAfterARestartGivesANote(t *testing.T) {
	v := newEnv(t)
	m := fullMachine()
	v.withMachine(3, 6, m)
	v.twoWorkingThenQueued(t, 1)
	v.after(t, 10*time.Minute)
	v.withMachine(3, 6, m)
	// The clock moves on, so the new engine does not repeat the id of the first note.
	v.after(t, time.Minute)

	v.blockReviewer(t)
	v.tick(t)

	if got := v.slotNotes(t); len(got) != 2 {
		t.Errorf("the lead got %q, want the note from before the restart and one more", got)
	}
}

func TestANewWaitAfterAnEmptyQueueGetsANote(t *testing.T) {
	v := newEnv(t)
	m := fullMachine()
	v.withMachine(4, 6, m)
	v.twoWorkingThenQueued(t, 1)
	v.after(t, 10*time.Minute)
	m.others["web"] = 3
	v.tick(t)

	v.create(t, 4, 1, task.Queued)
	v.tick(t)
	v.after(t, 10*time.Minute)

	want := []string{firstNote, "Task t4 has waited 10 minutes for a worker slot. " +
		"This machine has 6 active tasks and max_workers_machine is 6. This factory has 3, and web has 3."}
	if got := v.slotNotes(t); !slices.Equal(got, want) {
		t.Errorf("the lead got %q, want %q", got, want)
	}
}
