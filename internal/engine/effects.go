package engine

import (
	"errors"
	"fmt"

	"github.com/JacobJNilsson/simple-factory/internal/engine/delivery"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// save stamps and writes a task, then rewrites status.md.
func (e *Engine) save(t task.Task) error {
	t.Updated = e.c.Now()
	return e.saveUnstamped(t)
}

// saveUnstamped writes a task and rewrites status.md, but keeps Updated.
// A blocked report and its answer use it, because the slot note counts a push wait from Updated.
// Every state change passes here, so a task that left its push agent no longer waits for a push.
func (e *Engine) saveUnstamped(t task.Task) error {
	if t.Pushing && !e.atPushAgent(t) {
		t.LeavePush()
	}
	if err := e.freePausedSlot(&t); err != nil {
		return err
	}
	e.tickList = nil
	if err := e.st.Save(t); err != nil {
		return err
	}
	if !t.Pushing {
		if err := e.dropPushNotes(t.ID); err != nil {
			return &savedError{err}
		}
	}
	if err := e.refreshStatus(); err != nil {
		return &savedError{err}
	}
	return nil
}

// savedError is a failure after the save of a task, so the change of the task stands.
type savedError struct{ err error }

func (e *savedError) Error() string { return e.err.Error() }

func (e *savedError) Unwrap() error { return e.err }

// refreshStatus rewrites status.json and then status.md. A reader detects an older sfy when status.md is newer than status.json.
// It tries both writes and returns both errors.
func (e *Engine) refreshStatus() error {
	tasks, err := e.shownTasks()
	if err != nil {
		return err
	}
	data, jsonErr := store.RenderStatusJSON(e.statusTasks(tasks))
	if jsonErr == nil {
		jsonErr = e.st.WriteStatusJSON(data)
	}
	return errors.Join(jsonErr, e.st.WriteStatus(e.renderStatus(tasks)))
}

// newID returns an id that sorts in the order of the calls and never repeats, because the counter breaks ties within one clock tick.
func (e *Engine) newID() string {
	e.counter++
	return fmt.Sprintf("%019d-%06d", e.c.Now().UnixNano(), e.counter)
}

// storeMessage stores a message without a note. Its id sorts in send order.
// It marks the receiver, so the next tick wakes it when its session is closed.
// A message for the lead during a noted pause stays in the inbox, because the summary at the resume counts it.
func (e *Engine) storeMessage(to, from, body string) error {
	mark := ""
	if _, paused := e.paused(); paused && to == protocol.Lead && from != "operator" {
		noted, err := e.st.PauseNoted()
		if err != nil {
			return err
		}
		if noted {
			mark = delivery.WaitedID
		}
	}
	return e.storeMarked(to, from, body, mark)
}

// storeMarked is storeMessage for a message whose id ends with mark.
func (e *Engine) storeMarked(to, from, body, mark string) error {
	if err := e.st.Send(store.Message{ID: e.newID() + mark, From: from, To: to, Body: body, Created: e.c.Now()}); err != nil {
		return err
	}
	// A message that waits wakes nobody, also when another unread message could.
	if mark != delivery.WaitedID {
		e.markWake(to)
	}
	return nil
}

// message stores a message and tells the receiver. A message for a claimed task goes to its program instead.
func (e *Engine) message(to, from, body string) error {
	if claimed, err := e.toClaim(to, from, body); claimed {
		return err
	}
	if err := e.storeMessage(to, from, body); err != nil {
		return err
	}
	return e.notes.Message(to, "new message")
}

// noReportNote is the reminder for a turn that ended without a report.
const noReportNote = "Your turn ended without a report. If you need an answer, run sfy report blocked <question>."

// reviewWaitNote replaces the reminder for a worker whose task is in review, because sfy refuses every report it may run then.
const reviewWaitNote = "The task is in review. Wait for the verdict. Do not run sfy report."

// endSessions stops every task session and every round session of a task, and forgets their state.
// The shell agent of the task stops after the first task session, so a check result cannot outlive the worker.
func (e *Engine) endSessions(t task.Task) error {
	for i, name := range e.sess.allSessions(t) {
		if err := e.sess.end(name); err != nil {
			return err
		}
		if i == 0 {
			delete(e.checking, t.ID)
		}
	}
	return nil
}

// endApproved ends the sessions of an approved task and records that they ended, so the tick stops them no more.
func (e *Engine) endApproved(t task.Task) error {
	if err := e.endSessions(t); err != nil {
		return err
	}
	e.sess.ended[t.ID] = true
	return nil
}

// cleanup ends a task's sessions and removes the workspace unless it holds work.
// It clears Dir, and Tick retries it for done and cancelled tasks that still have a Dir.
// It keeps Updated, so the age of a done or cancelled task counts from when it entered that state.
func (e *Engine) cleanup(t task.Task) error {
	if t.Dir == "" {
		return nil
	}
	if err := e.endSessions(t); err != nil {
		return err
	}

	holds, err := e.w.HoldsWork(t)
	if err != nil {
		return err
	}
	if !holds {
		if err := e.w.Remove(t); err != nil {
			return err
		}
	}

	dir := t.Dir
	t.Dir = ""
	// The save comes first, so a failed save retries the whole cleanup and the lead hears of a kept workspace once.
	if err := e.saveUnstamped(t); err != nil {
		return err
	}
	if holds {
		return e.message("lead", "sfy", keptNote(t, dir))
	}
	return nil
}

// keptNote tells the lead that sfy kept the workspace dir of the finished task t, because it holds work.
func keptNote(t task.Task, dir string) string {
	return fmt.Sprintf("Task %s is %s, but its workspace %s still holds work, so sfy kept it.", t.ID, t.State, dir)
}
