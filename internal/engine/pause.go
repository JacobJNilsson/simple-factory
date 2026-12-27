package engine

import (
	"errors"
	"fmt"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

const (
	// pauseNote tells the lead that a pause began. It takes who set the pause.
	pauseNote = "This factory is paused by %s. sfy starts no worker for a queued task, and it sends running workers and reviewers no new text. " +
		"Do not do the tasks yourself. Run sfy resume only on the operator's word."
	resumeNote = "The pause of the factory has ended."
	// goOnNote restarts a session that ended its turn during a pause.
	goOnNote = "Go on, and report as usual."
)

// pausedSession reports whether a pause holds the texts of a session. The lead is never paused.
func (e *Engine) pausedSession(name string) bool {
	_, paused := e.paused()
	return paused && name != protocol.Lead
}

// applyPause tells the lead once when a pause begins, and sends what the pause held when it has ended.
// The store records the first step, so a new sfy process still does the second one.
func (e *Engine) applyPause() error {
	p, paused := e.paused()
	noted, err := e.st.PauseNoted()
	if err != nil || paused == noted {
		return err
	}
	if paused {
		// The record comes first, so a failure to write it cannot send the note at every tick.
		if err := e.st.SetPauseNoted(true); err != nil {
			return err
		}
		if err := e.storeMessage(protocol.Lead, "sfy", fmt.Sprintf(pauseNote, p.By)); err != nil {
			return errors.Join(err, e.st.SetPauseNoted(false))
		}
		return e.notes.Message(protocol.Lead, "new message")
	}
	tasks, err := e.tickTasks()
	if err != nil {
		return err
	}
	var storeErrs, noteErrs []error
	for _, t := range tasks {
		if !t.State.Active() || t.Claim.Ref != "" {
			continue
		}
		names := []string{e.workerOf(t)}
		if e.waitsForVerdict(t) {
			names = append(names, e.reviewerOf(t))
		}
		for _, name := range names {
			stored, err := e.resumeSession(t, name)
			if !stored {
				storeErrs = append(storeErrs, err)
				continue
			}
			noteErrs = append(noteErrs, err)
		}
	}
	if err := e.storeMessage(protocol.Lead, "sfy", resumeNote); err != nil {
		storeErrs = append(storeErrs, err)
	} else {
		noteErrs = append(noteErrs, e.notes.Message(protocol.Lead, "new message"))
	}
	// A message that is not stored would be lost, so the next tick tries all of them again.
	if len(storeErrs) == 0 {
		storeErrs = append(storeErrs, e.st.SetPauseNoted(false))
	}
	return errors.Join(append(storeErrs, noteErrs...)...)
}

// resumeSession tells the waited-on session to go on, and gives any other session its unread messages.
// A blocked agent gets nothing, because it waits for its answer. stored is false when a message could not be read or stored.
func (e *Engine) resumeSession(t task.Task, name string) (stored bool, err error) {
	if t.Blocked.Agent == name {
		return true, nil
	}
	if name == e.waitedOn(t) {
		if err := e.storeMessage(name, "sfy", goOnNote); err != nil {
			return false, err
		}
	} else {
		unread, err := e.st.Unread(name)
		if err != nil || len(unread) == 0 {
			return err == nil, err
		}
		// The wake of a closed session was dropped during the pause.
		e.markWake(name)
	}
	return true, e.notes.Message(name, "resume")
}
