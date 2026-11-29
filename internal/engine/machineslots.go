package engine

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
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

// machineLoad is the count of active tasks on the machine when max_workers_machine holds back a queued task.
type machineLoad struct {
	local int
	// others maps each other factory's name to its active tasks.
	others map[string]int
}

// machineFull returns the machine's load when the local tasks and the claim's tasks reach max_workers_machine.
// It returns nil for a nil claim, or while the machine has a free slot.
func (e *Engine) machineFull(claim *MachineClaim, local int) *machineLoad {
	if claim == nil {
		return nil
	}
	load := &machineLoad{local: local, others: claim.Others}
	if load.total() < e.cfg.MaxWorkersMachine {
		return nil
	}
	return load
}

func (l machineLoad) total() int {
	n := l.local
	for _, count := range l.others {
		n += count
	}
	return n
}

// sentences says how many tasks are active on the machine and in each factory that has any, with other factories in name order.
func (l machineLoad) sentences(machineCap int) string {
	tasks := "tasks"
	if l.total() == 1 {
		tasks = "task"
	}
	counts := []string{fmt.Sprintf("This factory has %d", l.local)}
	for _, name := range slices.Sorted(maps.Keys(l.others)) {
		if l.others[name] > 0 {
			counts = append(counts, fmt.Sprintf("%s has %d", name, l.others[name]))
		}
	}
	list := counts[0]
	if len(counts) > 1 {
		list = strings.Join(counts[:len(counts)-1], ", ") + ", and " + counts[len(counts)-1]
	}
	return fmt.Sprintf("This machine has %d active %s and max_workers_machine is %d. %s.", l.total(), tasks, machineCap, list)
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
