package engine

import (
	"errors"
	"fmt"
	"strings"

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
	if err := e.st.Save(t); err != nil {
		return err
	}
	return e.refreshStatus()
}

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

// storeMessage stores a message without a note. Its id sorts in send order and never repeats, because the counter breaks ties within one clock tick.
// It marks the receiver, so the next tick wakes it when its session is closed.
func (e *Engine) storeMessage(to, from, body string) error {
	e.counter++
	now := e.c.Now()
	if err := e.st.Send(store.Message{
		ID: fmt.Sprintf("%019d-%06d", now.UnixNano(), e.counter), From: from, To: to, Body: body, Created: now,
	}); err != nil {
		return err
	}
	e.markWake(to)
	return nil
}

// message stores a message and tells the receiver.
func (e *Engine) message(to, from, body string) error {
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

// cleanup ends a task's sessions, calls RemoveClones when the task has no repo, and removes the workspace unless it holds work.
// It clears Dir and names the kept clones in the note, and Tick retries it for done and cancelled tasks that still have a Dir.
func (e *Engine) cleanup(t task.Task) error {
	if t.Dir == "" {
		return nil
	}
	if err := e.endSessions(t); err != nil {
		return err
	}

	var clones []string
	if t.Repo == "" {
		var err error
		if clones, err = e.w.RemoveClones(t); err != nil {
			return err
		}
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
	if err := e.save(t); err != nil {
		return err
	}
	if holds {
		return e.message("lead", "sfy", keptNote(t, dir, clones))
	}
	return nil
}

// keptNote tells the lead that sfy kept the workspace dir of the finished task t, because it holds work.
// It names the clones that sfy kept in that workspace, and it names none when clones is empty.
func keptNote(t task.Task, dir string, clones []string) string {
	note := fmt.Sprintf("Task %s is %s, but its workspace %s still holds work, so sfy kept it.", t.ID, t.State, dir)
	if len(clones) > 0 {
		note += " sfy kept these clones, because they may hold work: " + strings.Join(clones, ", ") + "."
	}
	return note
}
