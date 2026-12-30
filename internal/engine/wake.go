package engine

import (
	"errors"
	"fmt"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

// wakeNote is the first message of a woken worker or reviewer.
const wakeNote = "sfy woke this session, because a message arrived for it. Run: sfy inbox"

// leadWokeNote is the notify text after a lead wake that worked, so the operator looks at the lead's dialogs.
const leadWokeNote = "sfy woke the lead, because a message arrived for it."

// wakes reports whether the kind of the named session has waking on.
func (e *Engine) wakes(name string) bool {
	k, ok := e.kindOf(name)
	if !ok {
		return false
	}
	switch k {
	case worker:
		return e.cfg.Wake.Worker
	case reviewer:
		return e.cfg.Wake.Reviewer
	case lead:
		// sfy did not start a registered lead, so it has no settings or conversation to resume.
		return name == protocol.Lead && e.cfg.Wake.Lead && e.lead != nil && !e.registeredLead()
	}
	return false
}

// markWake makes the next tick wake the named session, when its kind has waking on.
func (e *Engine) markWake(name string) {
	if e.wakes(name) {
		e.wakeCap.Mark(name)
	}
}

// wakeSessions is the tick step that wakes each session that got a message since the last tick.
// It checks each session again, because its task may have moved on since the message.
func (e *Engine) wakeSessions() error {
	var errs []error
	for _, name := range e.wakeCap.Due() {
		ok, err := e.canWake(name)
		if err != nil {
			errs = append(errs, err)
		}
		if ok {
			_, err := e.wakeOne(name)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// canWake reports whether the task still needs the session, its alive check answers gone, it has an unread message, the cap allows a wake,
// and the task has a slot. The error comes from the inbox, from the note that tells the lead about the cap, or from the slot check.
func (e *Engine) canWake(name string) (bool, error) {
	// A lead whose start has not returned yet may still come up, so a second wake would start a second lead.
	if name == protocol.Lead && e.leadStarting {
		return false, nil
	}
	if e.down.Load() || !e.wakes(name) || !e.taskNeeds(name) {
		return false, nil
	}
	if e.sess.probe(name) != sessionGone {
		return false, nil
	}
	unread, err := e.st.Unread(name)
	if err != nil || len(e.notes.Givable(unread)) == 0 {
		return false, err
	}
	if ok, err := e.underCap(name); !ok {
		return false, err
	}
	return e.admitGone(name)
}

// admitGone reports whether a session may wake under the slot caps. The gone waited-on session of a task needs a free slot, as a resume does.
// Without one, the task saves a slot wait, and the message stays unread until the tick grants the slot. Every other session may wake.
func (e *Engine) admitGone(name string) (bool, error) {
	id, ok := e.sess.proc.ParseSession(name)
	if !ok {
		return true, nil
	}
	t, err := e.st.Task(id.Task)
	if err != nil || t.Gone != name {
		return err == nil, err
	}
	admitted, err := e.admit(&t)
	if err != nil || admitted {
		return admitted, err
	}
	return false, e.saveUnstamped(t)
}

// taskNeeds reports whether the session's task still runs it and may go on now.
// A session of a task that waits for a slot stays closed until the tick grants the slot.
func (e *Engine) taskNeeds(name string) bool {
	_, claimed := e.claimed(name)
	return !claimed && e.live(name) == nil && e.needsReviewer(name) && !e.holdsNotes(name)
}

// needsReviewer reports whether a session is no reviewer, or the reviewer that its task waits for.
// A reviewer that gave its verdict is still the reviewer of the round, but no task needs it any more.
func (e *Engine) needsReviewer(name string) bool {
	id, ok := e.sess.proc.ParseSession(name)
	if !ok || !id.Reviewer {
		return true
	}
	t, err := e.st.Task(id.Task)
	return err == nil && e.waitsForVerdict(t)
}

// underCap reports whether the session woke fewer than wake.max_per_hour times in the last hour.
// When the cap stops a wake, it tells the lead once for each window.
func (e *Engine) underCap(name string) (bool, error) {
	ok, first, until := e.wakeCap.Allow(name, e.c.Now())
	if !first {
		return ok, nil
	}
	// A capped session woke exactly this often, because every wake asks Allow first.
	times, at := e.cfg.Wake.MaxPerHour, until.Format("15:04")
	e.logf("woke %s %d times in the last hour, so it wakes it no more before %s", name, times, at)
	// The lead cannot hear of its own cap, so only the log names it.
	if name == protocol.Lead {
		return false, nil
	}
	return false, e.message("lead", "sfy", fmt.Sprintf(
		"sfy woke %s %d times in the last hour, so it wakes it no more before %s. Its messages wait in its inbox.", name, times, at))
}

// wakeOne resumes the recorded conversation of a session, counts the wake toward the cap, and reports whether the wake worked.
// A wake of the task's gone session clears Gone, so the task holds its slot again.
// A failed wake of a worker or a reviewer leaves the message unread and the task as it is, and tells the lead.
func (e *Engine) wakeOne(name string) (bool, error) {
	e.wakeCap.Record(name, e.c.Now())
	if name == protocol.Lead {
		e.wakeLead()
		return true, nil
	}
	id, _ := e.sess.proc.ParseSession(name)
	t, err := e.st.Task(id.Task)
	if err == nil {
		err = e.sess.resume(t, e.sess.sessionAgent(t, id.Reviewer), wakeNote)
	}
	if err != nil {
		e.sess.agent(name).unresumed = true
		e.logf("could not wake %s: %v", name, err)
		return false, e.message("lead", "sfy", fmt.Sprintf(
			"sfy could not wake %s: %v. Its messages wait in its inbox. Run sfy task feedback %s <text> to start a new worker, or sfy task cancel %s.",
			name, err, id.Task, id.Task))
	}
	e.logf("woke %s: a message waits", name)
	if t.Gone != name {
		return true, nil
	}
	t.Gone = ""
	return true, e.saveUnstamped(t)
}

// wakeLead resumes the lead's conversation, and the launcher may take long to start it.
// So wakeLead prepares the start under the lock and runs the launcher's start in the background.
func (e *Engine) wakeLead() {
	spec, err := e.lead.WakeSpec()
	if err == nil {
		// A failure does not stop the wake, because a text that stays held goes to the new lead at its first hook.
		if herr := e.handOverTexts("it started the lead again"); herr != nil {
			e.logf("could not hand the held texts to lead: %v", herr)
		}
		err = e.sess.resetLead(spec.Name)
	}
	if err != nil {
		e.leadStarted(err)
		return
	}
	e.leadStarting = true
	l := e.l
	e.goSafely("lead start", func() { e.leadWoke(Safely(func() error { return l.Start(spec) })) })
}

// leadWoke takes the lock and records the result of a lead start that ran in the background.
func (e *Engine) leadWoke(err error) {
	e.lock()
	defer e.mu.Unlock()
	e.leadStarted(err)
}

// leadStarted records the result of a lead wake under the lock and tells the operator through the notify template.
// A failure stores no message, because no session can hear it. A failed notify goes to the log only.
func (e *Engine) leadStarted(err error) {
	e.leadStarting = false
	// A check during the start can answer gone, because the lead is not up yet.
	e.sess.dropAnswer(protocol.Lead)
	text := leadWokeNote
	if err != nil {
		e.logf("could not wake lead: %v", err)
		text = "sfy could not wake the lead: " + err.Error()
	} else {
		e.logf("woke lead: a message waits")
	}
	if err := e.l.Notify(protocol.Lead, text); err != nil {
		e.logf("notify of lead failed: %v", err)
	}
}
