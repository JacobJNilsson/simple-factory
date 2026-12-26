package engine

import (
	"errors"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/engine/slots"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

const (
	// hookBudget is the time that all start hook calls of one tick share, because the tick holds the engine lock and the machine's start lock during them.
	hookBudget = 2 * time.Second
	// hookRetry is how long sfy holds a task back after a wait answer, so a free slot does not start one hook process in every tick.
	hookRetry = 10 * time.Second
	// hookLogEvery limits the log lines of a hook that keeps failing for one task.
	hookLogEvery = time.Minute
)

// StartHook says whether a queued task may start now.
type StartHook interface {
	// Ask returns false when the task must wait. It returns an error when it has no answer by deadline.
	Ask(q StartQuestion, deadline time.Time) (start bool, err error)
}

// StartQuestion is what a StartHook learns about the task that sfy is about to start.
type StartQuestion struct {
	Task string
	// Repo is the text of the task's "## Repo" section, and empty for a task without one.
	Repo string
	// Active counts the active tasks that sfy applies to the caps, and Max is max_workers_machine.
	Active, Max int
}

// SetStartHook makes the engine ask h before it starts the first worker of a queued task.
func (e *Engine) SetStartHook(h StartHook) {
	e.lock()
	defer e.mu.Unlock()
	e.startHook = h
}

// heldByHook returns the ids of the tasks that the start hook told to wait less than hookRetry ago.
func (e *Engine) heldByHook(tasks []task.Task) map[string]bool {
	held := map[string]bool{}
	for _, t := range tasks {
		if at, ok := e.hookWaits[t.ID]; ok && e.c.Now().Sub(at) < hookRetry {
			held[t.ID] = true
		}
	}
	return held
}

// askStart reports whether the start hook lets t start. running and claim give the active tasks, as for the caps.
// budget is the time that the tick has left for calls, and the call takes its time from it.
// A hook that gives no answer lets the task start.
func (e *Engine) askStart(t task.Task, running int, claim *MachineClaim, budget *time.Duration) bool {
	if e.startHook == nil {
		return true
	}
	start, err := false, errors.New("the calls of this tick used all their time")
	if *budget > 0 {
		load := slots.Load{Local: running}
		if claim != nil {
			load.Others = claim.Others
		}
		begin := time.Now()
		start, err = e.startHook.Ask(StartQuestion{Task: t.ID, Repo: t.Repo, Active: load.Total(), Max: e.cfg.MaxWorkersMachine}, begin.Add(*budget))
		*budget -= time.Since(begin)
	}
	if err != nil {
		if at, logged := e.hookLogged[t.ID]; !logged || e.c.Now().Sub(at) >= hookLogEvery {
			e.hookLogged[t.ID] = e.c.Now()
			e.logf("start hook gave no answer for task %s, so sfy starts it: %v", t.ID, err)
		}
		return true
	}
	if !start {
		e.hookWaits[t.ID] = e.c.Now()
	}
	return start
}
