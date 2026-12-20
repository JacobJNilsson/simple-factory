package engine

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/engine/slots"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// MachineSlots counts the active tasks of the other factories on this machine, for the cap of max_workers_machine.
type MachineSlots interface {
	// Claim takes the machine's start lock and counts the other factories' active tasks.
	// A nil claim with a nil error means that another factory holds the lock.
	Claim() (*MachineClaim, error)
	// ShowWait tells the other factories that this factory waits for a machine slot. A nil wait says that it does not wait.
	ShowWait(*slots.Wait) error
}

// MachineClaim holds the machine's start lock until Release.
// Release comes after the last worker start, so the next factory counts the new tasks.
type MachineClaim struct {
	// Others maps each other factory's name to its active tasks. A factory with none may be missing.
	Others map[string]int
	// Waits maps each other factory's name to its shown wait. A factory with no active task may have one.
	Waits   map[string]slots.Wait
	Release func()
}

// SetMachineSlots makes the engine apply max_workers_machine. Without it, only max_workers applies.
func (e *Engine) SetMachineSlots(m MachineSlots) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.machine = m
}

// claimMachine returns the claim that counts the other factories, or a nil claim when the machine has no cap for this tick.
// It returns ok false when the tick must start nothing, because another factory holds the lock or the count failed.
// It counts only when canStart is true, because the count takes the machine's lock. Without MachineSlots, the machine has no cap.
func (e *Engine) claimMachine(canStart bool) (claim *MachineClaim, ok bool, err error) {
	if e.machine == nil || !canStart {
		return nil, true, nil
	}
	claim, err = e.machine.Claim()
	if err != nil {
		return nil, false, errors.Join(err, e.tellCountFailed(err))
	}
	if claim == nil {
		return nil, false, nil
	}
	e.countTold = false
	return claim, true, nil
}

// machineHolds returns the machine's load when this factory may not take a slot now.
// That is when the local tasks and the claim's tasks reach max_workers_machine, or when another waiting factory goes first.
// since is the oldest wait of this factory, which breaks a tie in the active tasks.
// It returns nil for a nil claim, or when this factory may take a slot.
func (e *Engine) machineHolds(claim *MachineClaim, local int, since time.Time) *slots.Load {
	if claim == nil {
		return nil
	}
	return slots.Held(claim.Others, claim.Waits, local, since, e.cfg.MaxWorkersMachine)
}

// showWait shows the wait of the held tasks, which only max_workers_machine holds back. An empty list shows no wait.
// It does nothing without MachineSlots.
func (e *Engine) showWait(held []task.Task) error {
	if e.machine == nil {
		return nil
	}
	if len(held) == 0 {
		return e.machine.ShowWait(nil)
	}
	return e.machine.ShowWait(&slots.Wait{MachineCap: e.cfg.MaxWorkersMachine, Since: e.waitedSince(held)})
}

// waitedSince returns the earliest start of a wait among the tasks.
// A task counts from its slot wait, or else from the time in memory, or else from now.
func (e *Engine) waitedSince(held []task.Task) time.Time {
	since := e.c.Now()
	for _, t := range held {
		from := t.SlotWait
		if from.IsZero() {
			from = e.slotWait[t.ID]
		}
		if !from.IsZero() && from.Before(since) {
			since = from
		}
	}
	return since
}

// stillWaiting returns the tasks that still wait for a slot after some starts: the waiters, then the ready tasks that did not start.
func stillWaiting(waiters, ready []task.Task, started map[string]bool) []task.Task {
	return slices.Concat(waiters, slices.DeleteFunc(slices.Clone(ready), func(t task.Task) bool { return started[t.ID] }))
}

// tellCountFailed tells the lead once that sfy cannot count the machine's active tasks. A count that works allows the next message.
func (e *Engine) tellCountFailed(err error) error {
	if e.countTold {
		return nil
	}
	merr := e.message("lead", "sfy", fmt.Sprintf("sfy starts no worker, because it cannot count the active tasks on this machine: %v", err))
	e.countTold = merr == nil
	return merr
}
