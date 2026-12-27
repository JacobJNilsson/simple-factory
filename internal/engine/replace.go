package engine

import (
	"fmt"
	"strings"

	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// goneForGood reports whether the worker session name of t is gone and sfy cannot resume it.
// A failed alive check is not gone, and a parked new start already replaces the session.
func (e *Engine) goneForGood(t task.Task, name string) (bool, error) {
	if id, ok := e.sess.proc.ParseSession(name); !ok || id.Reviewer {
		return false, nil
	}
	parked, err := e.st.Parked(t.ID)
	if p, ok := parked[name]; err != nil || (ok && !p.Resume && !p.GoOn) {
		return false, err
	}
	if !e.sess.isGone(name) {
		return false, nil
	}
	unread, err := e.st.Unread(name)
	if err != nil {
		return false, err
	}
	if !e.wakes(name) || e.sess.agent(name).unresumed || resumeFailed(unread) {
		return true, nil
	}
	spec := e.sess.specFor(t, e.agentOf(t, name), "")
	spec.Resume = true
	return !e.l.Resumes(spec), nil
}

// agentOf returns the claude agent of the worker session name of t.
func (e *Engine) agentOf(t task.Task, name string) string {
	if at := t.Position(); e.proc.Agents[at.Agent].Role().RunsSession() && e.sess.nameOf(t, at.Agent) == name {
		return at.Agent
	}
	return e.sess.sessionAgent(t, false)
}

// replaceWorker starts a new worker in place of the gone session name, with the feedback body and the unread messages.
// The start is parked first, so it waits for a slot or the end of a pause, and a failed start runs again.
func (e *Engine) replaceWorker(t task.Task, name, body string) error {
	agent := e.agentOf(t, name)
	unread, err := e.st.Unread(name)
	if err != nil {
		return err
	}
	// The stop removes what remains of the session, because a start fails on a name that a terminal session still holds.
	if err := e.sess.stop(name); err != nil {
		return err
	}
	if err := e.sess.end(name); err != nil {
		return err
	}
	// The lead already knows of the gone session, so a wait for the new one tells it nothing.
	e.sess.agent(name).probe.goneTold = true
	delete(e.checking, t.ID)
	t.Gone = ""
	if t.Blocked.Agent == name {
		t.Blocked = task.Block{}
	}
	if t.SlotWait.IsZero() {
		if _, err := e.admit(&t); err != nil {
			return err
		}
	}
	prompt := e.replacementPrompt(t, body, unread)
	t.Pending = nil
	if err := e.sess.park(t, e.sess.specFor(t, agent, prompt)); err != nil {
		return err
	}
	if err := e.save(t); err != nil {
		return err
	}
	ids := make([]string, len(unread))
	for i, m := range unread {
		ids[i] = m.ID
	}
	if err := e.st.MarkRead(name, ids); err != nil {
		return err
	}
	if !t.SlotWait.IsZero() {
		return nil
	}
	_, err = e.runParked(t)
	return err
}

// replacementPrompt returns the first message of a worker that takes over from a gone one.
func (e *Engine) replacementPrompt(t task.Task, body string, unread []store.Message) string {
	var b strings.Builder
	b.WriteString(e.firstMessage(t, t.Position(), handoff{}, t.Pending))
	for _, m := range unread {
		fmt.Fprintf(&b, "\nAn unread message from %s:\n\n%s\n", m.From, m.Body)
	}
	b.WriteString("\nFeedback:\n\n" + body + "\n")
	if t.Repo != "" {
		b.WriteString("\n" + holdPush + "\n")
	}
	if t.HoldsPush() {
		b.WriteString("\n" + operatorHold + "\n")
	}
	b.WriteString("\nAn earlier worker of this task is gone. This workspace and its branch may hold its earlier work. " +
		"The branch may already be pushed or integrated into the default branch. Address the feedback on top of that work.\n")
	return b.String()
}
