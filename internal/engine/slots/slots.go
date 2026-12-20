// Package slots counts the tasks that hold a worker slot and says who may go on.
package slots

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// Count returns the number of slot holders and the queued tasks that wait for no other task, oldest first.
func Count(tasks []task.Task) (holders int, ready []task.Task) {
	for _, t := range tasks {
		if t.HoldsSlot() {
			holders++
		}
		if t.State == task.Queued && len(t.WaitingOn(tasks)) == 0 {
			ready = append(ready, t)
		}
	}
	return holders, ready
}

// Waiters returns the tasks that wait for a slot, oldest SlotWait first, then in number order.
func Waiters(tasks []task.Task) []task.Task {
	var out []task.Task
	for _, t := range tasks {
		if !t.SlotWait.IsZero() {
			out = append(out, t)
		}
	}
	slices.SortStableFunc(out, func(a, b task.Task) int { return a.SlotWait.Compare(b.SlotWait) })
	return out
}

// Load is the count of active tasks on the machine when max_workers_machine holds back a queued task.
type Load struct {
	Local int
	// Others maps each other factory's name to its active tasks.
	Others map[string]int
}

// Wait is how a factory shows that only max_workers_machine holds back its tasks.
type Wait struct {
	// MachineCap is the max_workers_machine that the waiting factory applies.
	MachineCap int `json:"max_workers_machine"`
	// Since is the start of the oldest wait among the factory's tasks that could take a slot.
	Since time.Time `json:"since"`
}

// Full returns the machine's load when the local tasks and the other factories' tasks reach machineCap.
// It returns nil while the machine has a free slot.
func Full(others map[string]int, local, machineCap int) *Load {
	load := &Load{Local: local, Others: others}
	if load.Total() < machineCap {
		return nil
	}
	return load
}

// Total returns the active tasks of this factory and all other factories.
func (l Load) Total() int {
	n := l.Local
	for _, count := range l.Others {
		n += count
	}
	return n
}

// Sentences says how many tasks are active on the machine and in each factory that has any, with other factories in name order.
func (l Load) Sentences(machineCap int) string {
	tasks := "tasks"
	if l.Total() == 1 {
		tasks = "task"
	}
	counts := []string{fmt.Sprintf("This factory has %d", l.Local)}
	for _, name := range slices.Sorted(maps.Keys(l.Others)) {
		if l.Others[name] > 0 {
			counts = append(counts, fmt.Sprintf("%s has %d", name, l.Others[name]))
		}
	}
	list := counts[0]
	if len(counts) > 1 {
		list = strings.Join(counts[:len(counts)-1], ", ") + ", and " + counts[len(counts)-1]
	}
	return fmt.Sprintf("This machine has %d active %s and max_workers_machine is %d. %s.", l.Total(), tasks, machineCap, list)
}
