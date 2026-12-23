package engine_test

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/engine/slots"
	"github.com/JacobJNilsson/simple-factory/internal/session"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// The tick starts a queued task only below max_workers and below max_workers_machine.
// The machine count comes from a claim on the machine's lock, which the tick holds until its last worker start returned.

// fakeMachineSlots answers Claim with the active tasks of other factories, and logs each claim and release in log.
type fakeMachineSlots struct {
	others map[string]int
	waits  map[string]slots.Wait
	busy   bool
	err    error
	log    *[]string
	// shown holds the argument of each ShowWait call.
	shown []*slots.Wait
}

func (m *fakeMachineSlots) Claim() (*engine.MachineClaim, error) {
	*m.log = append(*m.log, "claim")
	if m.err != nil || m.busy {
		return nil, m.err
	}
	return &engine.MachineClaim{Others: m.others, Waits: m.waits, Release: func() { *m.log = append(*m.log, "release") }}, nil
}

func (m *fakeMachineSlots) ShowWait(w *slots.Wait) error {
	m.shown = append(m.shown, w)
	return nil
}

// lastShown returns the wait of the latest ShowWait call. It fails the test when nothing called ShowWait.
func (m *fakeMachineSlots) lastShown(t *testing.T) *slots.Wait {
	t.Helper()
	if len(m.shown) == 0 {
		t.Fatal("the engine never called ShowWait")
	}
	return m.shown[len(m.shown)-1]
}

// loggingLauncher logs each session start in log, before the start can fail.
type loggingLauncher struct {
	*fakeLauncher
	log *[]string
}

func (l loggingLauncher) Start(s session.Spec) error {
	*l.log = append(*l.log, "start "+s.Name)
	return l.fakeLauncher.Start(s)
}

// withMachine replaces the engine with one that has the given caps and machine, and logs claims and starts in one log.
// Its queue_wait_note is 10 minutes.
func (v *env) withMachine(maxWorkers, machineCap int, m *fakeMachineSlots) *[]string {
	return v.withMachineWait(10*time.Minute, maxWorkers, machineCap, m)
}

// withMachineWait works as withMachine, with the given queue_wait_note.
func (v *env) withMachineWait(wait time.Duration, maxWorkers, machineCap int, m *fakeMachineSlots) *[]string {
	log := &[]string{}
	m.log = log
	cfg := config.Config{ReviewRounds: 3, MaxWorkers: maxWorkers, MaxWorkersMachine: machineCap, ResendMinutes: 5, QueueWaitNote: wait}
	v.e = engine.New(v.st, loggingLauncher{v.l, log}, v.ch, v.ws, cfg, v.clock)
	v.e.SetMachineSlots(m)
	return log
}

// create adds tasks t<first> to t<first+n-1> in the given state.
func (v env) create(t *testing.T, first, n int, state task.State) {
	t.Helper()
	for i := first; i < first+n; i++ {
		tk := task.Task{ID: fmt.Sprintf("t%d", i), Title: "Title", Description: "Do it.", Goal: "Done.", State: state, Source: "lead", Updated: v.clock.now}
		if state.Active() {
			tk.Dir = "/work/" + tk.ID
		}
		if err := v.st.Create(tk); err != nil {
			t.Fatal(err)
		}
	}
}

func TestATickStartsQueuedTasksOnlyBelowBothCaps(t *testing.T) {
	for _, c := range []struct {
		name                           string
		local, maxWorkers, cap, queued int
		others                         map[string]int
		wantStarts                     int
	}{
		{name: "one machine slot for two queued tasks", local: 0, maxWorkers: 2, cap: 3, queued: 2, others: map[string]int{"web": 2}, wantStarts: 1},
		{name: "a machine count above the cap", local: 1, maxWorkers: 3, cap: 2, queued: 1, others: map[string]int{"web": 3}, wantStarts: 0},
		{name: "local tasks count toward the machine cap", local: 1, maxWorkers: 3, cap: 3, queued: 2, others: map[string]int{"web": 1}, wantStarts: 1},
		{name: "max_workers below a free machine", local: 0, maxWorkers: 1, cap: 6, queued: 2, others: map[string]int{}, wantStarts: 1},
		{name: "both caps free", local: 0, maxWorkers: 2, cap: 6, queued: 3, others: map[string]int{"web": 1, "api": 2}, wantStarts: 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := newEnv(t)
			log := v.withMachine(c.maxWorkers, c.cap, &fakeMachineSlots{others: c.others})
			v.create(t, 1, c.local, task.Working)
			v.create(t, c.local+1, c.queued, task.Queued)

			v.tick(t)

			if got := countStarts(*log); got != c.wantStarts {
				t.Errorf("started %d workers, want %d: %v", got, c.wantStarts, *log)
			}
		})
	}
}

func TestTheEngineShowsAWaitOnlyWhenTheMachineHoldsATaskBack(t *testing.T) {
	first := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	older := first.Add(-time.Hour)
	for _, c := range []struct {
		name  string
		setup func(t *testing.T, v env, m *fakeMachineSlots)
		want  *slots.Wait
	}{
		{"the machine is full and one task is queued", func(t *testing.T, v env, m *fakeMachineSlots) {
			v.withMachine(3, 6, m)
			m.others = map[string]int{"web": 4}
			v.twoWorkingThenQueued(t, 1)
		}, &slots.Wait{MachineCap: 6, Since: first}},
		{"another factory holds the lock", func(t *testing.T, v env, m *fakeMachineSlots) {
			v.withMachine(3, 6, m)
			m.busy = true
			v.twoWorkingThenQueued(t, 1)
		}, &slots.Wait{MachineCap: 6, Since: first}},
		{"a task with a slot wait is older than the queued task", func(t *testing.T, v env, m *fakeMachineSlots) {
			v.withMachine(3, 3, m)
			m.others = map[string]int{"web": 2}
			v.create(t, 1, 1, task.Working)
			waiting := task.Task{ID: "t2", Title: "Title", Description: "Do it.", Goal: "Done.", State: task.Working, Source: "lead", Dir: "/work/t2", SlotWait: older}
			if err := v.st.Create(waiting); err != nil {
				t.Fatal(err)
			}
			v.create(t, 3, 1, task.Queued)
			v.tick(t)
		}, &slots.Wait{MachineCap: 3, Since: older}},
		{"max_workers is reached", func(t *testing.T, v env, m *fakeMachineSlots) {
			v.withMachine(2, 6, m)
			m.others = map[string]int{"web": 4}
			v.twoWorkingThenQueued(t, 1)
		}, nil},
		{"no task is ready", func(t *testing.T, v env, m *fakeMachineSlots) {
			v.withMachine(3, 6, m)
			m.others = map[string]int{"web": 4}
			v.create(t, 1, 2, task.Working)
			v.tick(t)
		}, nil},
		{"the worker start fails while a slot is free", func(t *testing.T, v env, m *fakeMachineSlots) {
			v.withMachine(3, 6, m)
			v.l.startErr = errors.New("no pane")
			v.create(t, 1, 1, task.Queued)
			_ = v.e.Tick()
		}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := newEnv(t)
			m := &fakeMachineSlots{}

			c.setup(t, v, m)

			if got := m.lastShown(t); !reflect.DeepEqual(got, c.want) {
				t.Errorf("shown wait = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestAFactoryWithAsManyTasksGoesFirstOnlyWithAnEarlierWait(t *testing.T) {
	for _, c := range []struct {
		name       string
		webSince   time.Duration
		wantStarts int
	}{
		{"web waited longer", -time.Minute, 0},
		{"web waited less", time.Minute, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := newEnv(t)
			m := &fakeMachineSlots{others: map[string]int{"web": 2}}
			log := v.withMachine(3, 6, m)
			m.waits = map[string]slots.Wait{"web": {MachineCap: 6, Since: v.clock.now.Add(c.webSince)}}
			v.create(t, 1, 2, task.Working)
			v.create(t, 3, 1, task.Queued)

			v.tick(t)

			if got := countStarts(*log); got != c.wantStarts {
				t.Errorf("started %d workers, want %d: %v", got, c.wantStarts, *log)
			}
		})
	}
}

func TestABusyLockKeepsTheShownWaitTime(t *testing.T) {
	v := newEnv(t)
	m := &fakeMachineSlots{others: map[string]int{"web": 4}}
	v.withMachine(3, 6, m)
	first := v.clock.now
	v.twoWorkingThenQueued(t, 1)

	m.busy = true
	v.after(t, time.Minute)

	if got, want := m.lastShown(t), (&slots.Wait{MachineCap: 6, Since: first}); !reflect.DeepEqual(got, want) {
		t.Errorf("shown wait = %+v, want %+v", got, want)
	}
}

func TestTheTickReleasesTheClaimAfterItsLastStart(t *testing.T) {
	v := newEnv(t)
	log := v.withMachine(2, 6, &fakeMachineSlots{})
	v.create(t, 1, 2, task.Queued)

	v.tick(t)

	if want := []string{"claim", "start worker-t1", "start worker-t2", "release"}; !slices.Equal(*log, want) {
		t.Errorf("log = %v, want %v", *log, want)
	}
}

func TestTheTickReleasesTheClaimAfterAFailedStart(t *testing.T) {
	v := newEnv(t)
	log := v.withMachine(2, 6, &fakeMachineSlots{})
	v.create(t, 1, 1, task.Queued)
	v.l.startErr = errors.New("no pane")

	if err := v.e.Tick(); err == nil {
		t.Fatal("want the start error")
	}

	if want := []string{"claim", "start worker-t1", "release"}; !slices.Equal(*log, want) {
		t.Errorf("log = %v, want %v", *log, want)
	}
}

func TestTheTickClaimsNothingWithoutAReadyTaskOrALocalSlot(t *testing.T) {
	for _, c := range []struct {
		name          string
		local, queued int
	}{
		{name: "no queued task", local: 0, queued: 0},
		{name: "no local slot", local: 1, queued: 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := newEnv(t)
			log := v.withMachine(1, 6, &fakeMachineSlots{})
			v.create(t, 1, c.local, task.Working)
			v.create(t, c.local+1, c.queued, task.Queued)

			v.tick(t)

			if slices.Contains(*log, "claim") {
				t.Errorf("log = %v, want no claim", *log)
			}
		})
	}
}

func TestABusyLockStartsNothingAndKeepsTheWaitTime(t *testing.T) {
	v := newEnv(t)
	m := &fakeMachineSlots{others: map[string]int{"web": 1}}
	log := v.withMachine(3, 3, m)
	v.twoWorkingThenQueued(t, 1)

	m.busy = true
	v.after(t, 5*time.Minute)
	m.busy = false
	v.after(t, 5*time.Minute)

	if got := countStarts(*log); got != 0 {
		t.Errorf("started %d workers, want 0: %v", got, *log)
	}
	if got := v.slotNotes(t); len(got) != 1 || !strings.Contains(got[0], "Task t3 has waited 10 minutes") {
		t.Errorf("the lead got %q, want one note that t3 waited 10 minutes", got)
	}
}

func TestTheLeadHearsOnceForEachRunOfFailedCounts(t *testing.T) {
	v := newEnv(t)
	m := &fakeMachineSlots{others: map[string]int{"web": 5}}
	log := v.withMachine(2, 6, m)
	v.create(t, 1, 2, task.Queued)
	failed := errors.New("no factories folder")

	for _, err := range []error{failed, failed, nil, failed} {
		m.err = err
		_ = v.e.Tick()
	}

	// Only the tick with a count starts a worker, and the machine has room for one.
	if got := countStarts(*log); got != 1 {
		t.Errorf("started %d workers, want 1: %v", got, *log)
	}
	var notes []string
	for _, msg := range v.inbox(t, "lead") {
		if strings.Contains(msg.Body, "cannot count the active tasks on this machine: no factories folder") {
			notes = append(notes, msg.Body)
		}
	}
	if len(notes) != 2 {
		t.Errorf("the lead got %q, want two notes", notes)
	}
}

// countStarts counts the worker starts in log.
func countStarts(log []string) int {
	n := 0
	for _, entry := range log {
		if strings.HasPrefix(entry, "start worker-") {
			n++
		}
	}
	return n
}
