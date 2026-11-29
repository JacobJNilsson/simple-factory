package engine

import (
	"errors"
	"fmt"
	"math"
)

// MachineSlots counts the active tasks of the other factories on this machine, for the cap of max_workers_machine.
type MachineSlots interface {
	// Claim takes the machine's start lock and counts the other factories' active tasks.
	// A nil claim with a nil error means that another factory holds the lock.
	Claim() (*MachineClaim, error)
}

// MachineClaim holds the machine's start lock until Release.
// Release comes after the last worker start, so the next factory counts the new tasks.
type MachineClaim struct {
	// Others maps each other factory's name to its active tasks. A factory with none may be missing.
	Others  map[string]int
	Release func()
}

// SetMachineSlots makes the engine apply max_workers_machine. Without it, only max_workers applies.
func (e *Engine) SetMachineSlots(m MachineSlots) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.machine = m
}

// machineFree returns how many more tasks may start under max_workers_machine, given the local active tasks.
// It returns ok false when the tick must start nothing, because another factory holds the lock or the count failed.
// It counts only when canStart is true, because the count takes the machine's lock. Without MachineSlots, the machine has no cap.
func (e *Engine) machineFree(local int, canStart bool) (free int, release func(), ok bool, err error) {
	if e.machine == nil || !canStart {
		return math.MaxInt, func() {}, true, nil
	}
	claim, err := e.machine.Claim()
	if err != nil {
		return 0, nil, false, errors.Join(err, e.tellCountFailed(err))
	}
	if claim == nil {
		return 0, nil, false, nil
	}
	e.countTold = false
	free = e.cfg.MaxWorkersMachine - local
	for _, n := range claim.Others {
		free -= n
	}
	return free, claim.Release, true, nil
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
