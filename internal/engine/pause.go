package engine

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/JacobJNilsson/simple-factory/internal/engine/delivery"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

const (
	// pauseNote tells the lead that a pause began. It takes who set the pause.
	pauseNote = "This factory is paused by %s. sfy starts no worker and no reviewer, and it sends running ones no new text. " +
		"Do not do the tasks yourself. Run sfy resume only on the operator's word."
	resumeNote = "The pause of the factory has ended."
	// goOnNote restarts a session that ended its turn during a pause.
	goOnNote = "Go on, and report as usual."
)

// pausedSession reports whether a pause holds a worker or a reviewer. The gate of the delivery step holds texts to the lead.
func (e *Engine) pausedSession(name string) bool {
	_, paused := e.paused()
	return paused && name != protocol.Lead
}

// applyPause tells the lead once when a pause begins. After the pause it runs the parked entries and sends what the pause held.
// The store records the first step, so a new sfy process still does the rest.
// The parked entries run at every tick without a pause, so a start that failed is tried again.
func (e *Engine) applyPause() error {
	p, paused := e.paused()
	noted, err := e.st.PauseNoted()
	if err != nil || (paused && noted) {
		return err
	}
	tasks, err := e.tickTasks()
	if err != nil {
		return err
	}
	if paused {
		// The entries come first, so after a failure the pause stays unnoted and the next tick writes them.
		if err := e.parkGoOns(tasks); err != nil {
			return err
		}
		if err := e.freeSlots(tasks); err != nil {
			return err
		}
		// The record comes first, so a failure to write it cannot send the note at every tick.
		if err := e.st.SetPauseNoted(true); err != nil {
			return err
		}
		if err := e.storeMarked(protocol.Lead, "sfy", fmt.Sprintf(pauseNote, p.Who()), delivery.PauseNoteID); err != nil {
			return errors.Join(err, e.st.SetPauseNoted(false))
		}
		return e.notes.Message(protocol.Lead, "new message")
	}
	var errs []error
	for _, t := range tasks {
		// An escalated task keeps its parked start until sfy task resume.
		if t.Claim.Ref != "" || (!t.State.Active() && t.State != task.Escalated) {
			continue
		}
		// A task with a slot wait keeps its entries until it gets its slot.
		var parked map[string]store.ParkEntry
		if t.SlotWait.IsZero() {
			parked, err = e.runParked(t)
		} else {
			parked, err = e.st.Parked(t.ID)
		}
		if err == nil && noted && t.State.Active() {
			err = e.resumeSessions(t, parked)
		}
		errs = append(errs, err)
	}
	// A failure keeps the record, so the next tick tries again.
	if err := errors.Join(errs...); !noted || err != nil {
		return err
	}
	// The record goes first, so the lead hears of the end once.
	if err := e.st.SetPauseNoted(false); err != nil {
		return err
	}
	summary, err := e.resumeSummary()
	if err == nil {
		err = e.storeMessage(protocol.Lead, "sfy", summary)
	}
	if err != nil {
		return errors.Join(err, e.st.SetPauseNoted(true))
	}
	return e.notes.Message(protocol.Lead, "new message")
}

// maxSummaryIDs is the most tasks that one list of the summary names.
const maxSummaryIDs = 20

// resumeSummary tells the lead what waits for it at the end of a pause.
func (e *Engine) resumeSummary() (string, error) {
	tasks, err := e.tickTasks()
	if err != nil {
		return "", err
	}
	unread, err := e.st.Unread(protocol.Lead)
	if err != nil {
		return "", err
	}
	var created, waiting []string
	for _, t := range tasks {
		_, blocked := e.openBlock(t)
		switch {
		case t.Claim.Ref != "":
		case t.State == task.New:
			created = append(created, t.ID)
		case blocked && t.State != task.Escalated:
			waiting = append(waiting, fmt.Sprintf("%s (%s, blocked)", t.ID, t.State))
		case t.State == task.Approved || t.State == task.Escalated:
			waiting = append(waiting, fmt.Sprintf("%s (%s)", t.ID, t.State))
		}
	}
	return fmt.Sprintf("%s New tasks: %s. Unread messages: %d, and sfy inbox shows them. Tasks that wait for you: %s.",
		resumeNote, countList(created), len(unread), countList(waiting)), nil
}

// countList gives the number of items and the first maxSummaryIDs of them, as in "2: t1, t2".
func countList(items []string) string {
	if len(items) == 0 {
		return "0"
	}
	list := strings.Join(items[:min(len(items), maxSummaryIDs)], ", ")
	if rest := len(items) - maxSummaryIDs; rest > 0 {
		list += fmt.Sprintf(" and %d more", rest)
	}
	return fmt.Sprintf("%d: %s", len(items), list)
}

// parkGoOns records each session that a task waits for, so the resume tells it to go on.
// A session with an open block waits for its answer, and a parked start already holds what its session gets.
func (e *Engine) parkGoOns(tasks []task.Task) error {
	var errs []error
	for _, t := range tasks {
		name := e.waitedOn(t)
		if t.Claim.Ref != "" || name == "" || name == t.Blocked.Agent {
			continue
		}
		entries, err := e.st.Parked(t.ID)
		if _, parked := entries[name]; err == nil && !parked {
			err = e.parkGoOn(t, name)
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// parkGoOn records that the waited-on session name of t goes on after the pause.
func (e *Engine) parkGoOn(t task.Task, name string) error {
	return e.st.Park(t.ID, name, store.ParkEntry{Agent: e.sess.sessionAgent(t, e.waitsForVerdict(t)), GoOn: true})
}

// freeSlots saves once each task that needs a slot wait, so each gets one.
// Each save puts its task before the earlier ones, so the reverse order lets the lowest number go on first.
func (e *Engine) freeSlots(tasks []task.Task) error {
	var errs []error
	for _, t := range slices.Backward(tasks) {
		if needsPauseWait(t) {
			errs = append(errs, e.saveUnstamped(t))
		}
	}
	return errors.Join(errs...)
}

// dropPushNotes removes the parked starts that ask task id for a push.
func (e *Engine) dropPushNotes(id string) error {
	entries, err := e.st.Parked(id)
	for name, p := range entries {
		if p.Push {
			err = errors.Join(err, e.st.Unpark(id, name))
		}
	}
	return err
}

// parkedStart reports whether a start waits for the worker of t. It holds more than a renewed push note.
func (e *Engine) parkedStart(t task.Task) (bool, error) {
	entries, err := e.st.Parked(t.ID)
	p, ok := entries[e.workerOf(t)]
	return ok && !p.GoOn, err
}

// runParked runs the parked entries of a task and returns them as they were. An entry that fails stays for the next tick.
func (e *Engine) runParked(t task.Task) (map[string]store.ParkEntry, error) {
	entries, err := e.st.Parked(t.ID)
	if err != nil {
		return nil, err
	}
	var errs []error
	for name, p := range entries {
		if !t.State.Active() && !p.GoOn {
			continue
		}
		// The entry goes first, so a failed removal cannot send its text twice.
		if err := e.st.Unpark(t.ID, name); err != nil {
			errs = append(errs, err)
			continue
		}
		// An entry that the task no longer needs is dropped.
		waited := name == e.waitedOn(t)
		_, checking := e.checking[t.ID]
		if (p.GoOn && (!waited || checking)) || (!waited && name != e.workerOf(t)) {
			continue
		}
		if err := e.runEntry(t, name, p); err != nil {
			errs = append(errs, err, e.st.Park(t.ID, name, p))
		}
	}
	return entries, errors.Join(errs...)
}

// runEntry starts or resumes the session of an entry, or tells a running one to go on.
func (e *Engine) runEntry(t task.Task, name string, p store.ParkEntry) error {
	switch {
	case p.GoOn && !e.sess.isGone(name):
		return e.storeMessage(name, "sfy", goOnNote)
	case p.GoOn || p.Resume:
		return e.resumeParked(t, p.Agent, name, cmp.Or(p.Prompt, goOnNote))
	}
	if err := e.sess.start(t, p.Agent, p.Prompt); err != nil {
		return e.startFailed(t, fmt.Errorf("task %s: start %s: %w", t.ID, name, err))
	}
	delete(e.startFails, t.ID)
	return nil
}

// resumeParked continues the conversation of a session with note. It ignores the wake settings.
// When that fails, the note waits in the inbox and the lead hears of it, as after a failed wake.
func (e *Engine) resumeParked(t task.Task, agent, name, note string) error {
	err := e.sess.resume(t, agent, note)
	if err == nil {
		return nil
	}
	// The message gets no wake mark, because a wake would fail in the same way.
	if serr := e.st.Send(store.Message{ID: e.newID() + failedResume, From: "sfy", To: name, Body: note, Created: e.c.Now()}); serr != nil {
		return errors.Join(err, serr)
	}
	// The note waits now, so a failure to tell the lead must not run the resume again.
	if merr := e.message(protocol.Lead, "sfy", fmt.Sprintf("sfy could not wake %s: %v. Its messages wait in its inbox.", name, err)); merr != nil {
		e.logf("telling the lead that %s did not resume failed: %v", name, merr)
	}
	return nil
}

// failedResume ends the id of a message that holds the note of a resume that failed.
const failedResume = "-unresumed"

// resumeFailed reports whether the unread messages hold the note of a resume that failed.
func resumeFailed(unread []store.Message) bool {
	return slices.ContainsFunc(unread, func(m store.Message) bool { return strings.HasSuffix(m.ID, failedResume) })
}

// resumeSessions brings back a gone waited-on session that had no entry, and gives each session the note for its unread messages.
// A blocked agent gets nothing, because it waits for its answer.
func (e *Engine) resumeSessions(t task.Task, parked map[string]store.ParkEntry) error {
	names := []string{e.workerOf(t)}
	if e.waitsForVerdict(t) {
		names = append(names, e.reviewerOf(t))
	}
	var errs []error
	for _, name := range names {
		if name == t.Blocked.Agent {
			continue
		}
		_, had := parked[name]
		_, checking := e.checking[t.ID]
		unread, err := e.st.Unread(name)
		errs = append(errs, err)
		// A resume of this gone session failed before, so neither a new try nor a wake can work.
		if resumeFailed(unread) && e.sess.isGone(name) {
			continue
		}
		if !had && !checking && name == e.waitedOn(t) && e.sess.isGone(name) {
			// Without a slot, the resume waits as an entry.
			if !t.SlotWait.IsZero() {
				errs = append(errs, e.parkGoOn(t, name))
				continue
			}
			errs = append(errs, e.resumeParked(t, e.sess.sessionAgent(t, e.waitsForVerdict(t)), name, goOnNote))
			// A session that is still gone did not resume, so a wake for its messages would fail too.
			if e.sess.isGone(name) {
				continue
			}
		}
		if len(unread) > 0 {
			// The wake of a closed session was dropped during the pause.
			e.markWake(name)
			errs = append(errs, e.notes.Message(name, "resume"))
		}
	}
	return errors.Join(errs...)
}
