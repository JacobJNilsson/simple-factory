package engine

import (
	"errors"
	"slices"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// admit decides whether a task that goes on gets a slot now. The caller saves t.
// It answers false and sets t.SlotWait when another task waits for a slot, when max_workers is reached, or when the machine is full.
// A machine claim that another factory holds, or a count that fails, counts as a full machine.
func (e *Engine) admit(t *task.Task) (bool, error) {
	tasks, err := e.st.Tasks()
	if err != nil {
		return false, err
	}
	others := slices.DeleteFunc(tasks, func(other task.Task) bool { return other.ID == t.ID })
	holders, _ := slotsAndReady(others)
	if len(slotWaiters(others)) > 0 || holders >= e.cfg.MaxWorkers {
		t.SlotWait = e.c.Now()
		return false, nil
	}
	claim, ok, err := e.claimMachine(true)
	if err != nil {
		e.logf("task %s waits for a slot, because sfy cannot count the machine: %v", t.ID, err)
	}
	if claim != nil {
		defer claim.Release()
	}
	if !ok || e.machineFull(claim, holders) != nil {
		t.SlotWait = e.c.Now()
		return false, nil
	}
	return true, nil
}

// slotWaiters returns the tasks that wait for a slot, oldest SlotWait first, then in number order.
func slotWaiters(tasks []task.Task) []task.Task {
	var out []task.Task
	for _, t := range tasks {
		if !t.SlotWait.IsZero() {
			out = append(out, t)
		}
	}
	slices.SortStableFunc(out, func(a, b task.Task) int { return a.SlotWait.Compare(b.SlotWait) })
	return out
}

// grantSlots lets the waiters go on in their order while a slot is free.
// It returns the new number of slot holders and the waiters that found no free slot.
func (e *Engine) grantSlots(waiters []task.Task, claim *MachineClaim, running int) (int, []task.Task, error) {
	var errs []error
	for i, t := range waiters {
		if running >= e.cfg.MaxWorkers || e.machineFull(claim, running) != nil {
			return running, waiters[i:], errors.Join(errs...)
		}
		granted, err := e.goOn(t)
		errs = append(errs, err)
		if granted {
			running++
		}
	}
	return running, nil, errors.Join(errs...)
}

// goOn gives a slot to a task that waits for one, and sends the new-message notes that the wait held.
// A task whose waited-on session is gone goes on through a wake of that session instead.
// It reports whether the task took the slot, which a failed save or a wake that did not work prevents.
func (e *Engine) goOn(t task.Task) (bool, error) {
	t.SlotWait = time.Time{}
	// The push wait note counts from Updated, so the grant keeps it.
	if err := e.saveUnstamped(t); err != nil {
		return false, err
	}
	if t.Gone != "" {
		return e.wakeGone(t.Gone)
	}
	names := []string{e.workerOf(t)}
	if e.waitsForVerdict(t) {
		names = append(names, e.reviewerOf(t))
	}
	var errs []error
	for _, name := range names {
		unread, err := e.st.Unread(name)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if len(unread) > 0 {
			errs = append(errs, e.notes.Message(name, "slot granted"))
		}
	}
	return true, errors.Join(errs...)
}

// wakeGone wakes the gone session of a task that got a slot, and reports whether the wake worked.
// A wake that the cap stops or that fails leaves the task without a slot and with Gone set, and the lead hears of it as for any wake.
func (e *Engine) wakeGone(name string) (bool, error) {
	if !e.wakes(name) {
		return false, nil
	}
	if ok, err := e.underCap(name); !ok {
		return false, err
	}
	return e.wakeOne(name)
}

// holdsNotes reports whether sfy holds the new-message notes of a session, because its task waits for a slot.
// It also holds them for a blocked worker, so the answer waits in the inbox until the worker gets a slot.
func (e *Engine) holdsNotes(name string) bool {
	id, ok := e.sess.parse(name)
	if !ok {
		return false
	}
	t, err := e.st.Task(id.task)
	if err != nil {
		return false
	}
	return !t.SlotWait.IsZero() || (t.Blocked.Worker && t.Blocked.Agent == name)
}
