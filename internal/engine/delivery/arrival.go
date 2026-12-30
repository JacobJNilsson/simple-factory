package delivery

import (
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/arrival"
	"github.com/JacobJNilsson/simple-factory/internal/store"
)

// lostLimit is how many texts of a session become lost in a row before sfy stops sending them again.
// A new transcript format can hide every sign, and then each repeat is a duplicate.
const lostLimit = 3

// Lost returns the lost texts of the sessions that sfy knows of, ordered by session and then by id.
func (d *Delivery) Lost() []store.Text {
	var lost []store.Text
	for _, name := range slices.Sorted(maps.Keys(d.sessions)) {
		texts, err := d.d.Mailbox.Texts(name)
		if err != nil {
			d.logf("reading the texts of %s failed: %v", name, err)
		}
		for _, t := range texts {
			if t.State == "lost" {
				lost = append(lost, t)
			}
		}
	}
	return lost
}

// entries returns the stored texts of a session by id.
func (d *Delivery) entries(name string) (map[string]store.Text, error) {
	texts, err := d.d.Mailbox.Texts(name)
	byID := make(map[string]store.Text, len(texts))
	for _, t := range texts {
		byID[t.ID] = t
	}
	return byID, err
}

// untracked returns the unread messages that sfy may give and has not given yet, or waits to give again from the note file.
// Only the arrival wait may send the other given messages again.
func (d *Delivery) untracked(name string) ([]store.Message, error) {
	unread, err := d.d.Mailbox.Unread(name)
	if err != nil {
		return nil, err
	}
	entries, err := d.entries(name)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(d.Givable(unread), func(m store.Message) bool {
		state := entries[m.ID].State
		return state == "given" || state == "lost"
	}), nil
}

// canTell reports whether the provider can tell if texts reach the session.
// It cannot tell for a session without a channel, also when an earlier start left files that the provider could read.
func (d *Delivery) canTell(name string) bool {
	if !d.hasChannel(name) {
		return false
	}
	ok, _ := d.d.Channel.CanTell(name)
	return ok
}

// queuedMessage returns the stored text of a message that sfy did not give yet.
func (d *Delivery) queuedMessage(name, id string) store.Text {
	return store.Text{ID: id, To: name, Kind: "message", State: "queued", Created: d.d.Now()}
}

// giveMessages records that the hook took, or sfy inbox printed, the texts with ids, so each one now waits for its sign of arrival.
// An id without a stored text is an untracked message. A text that already waits for its sign, or that is lost, stays as it is.
func (d *Delivery) giveMessages(name string, ids []string) {
	entries, err := d.entries(name)
	if err != nil {
		d.logf("reading the texts of %s failed: %v", name, err)
		return
	}
	for _, id := range ids {
		t, found := entries[id]
		if !found {
			t = d.queuedMessage(name, id)
		}
		// A second report of one give must not count twice.
		if t.State != "queued" {
			continue
		}
		if err := d.saveGive(&t); err != nil {
			d.logf("storing the text %s of %s failed: %v", id, name, err)
		}
	}
}

// saveGive counts one send of t and stores it.
// For a guarded session the send also marks a message read.
func (d *Delivery) saveGive(t *store.Text) error {
	t.Repeat = false
	d.give(t)
	if d.session(t.To).guarded {
		t.Guarded = true
		if err := d.d.Mailbox.MarkRead(t.To, []string{t.ID}); err != nil {
			return err
		}
	}
	return d.d.Mailbox.SaveText(*t)
}

// promoteDrained gives each queued text of texts when the note file of the session holds nothing.
// The hook took the text, or a new start removed the file. A hook can die, or sfy can miss its report,
// so the empty file counts as a send and the arrival wait decides what follows.
func (d *Delivery) promoteDrained(name string, texts []store.Text) error {
	if d.d.Channel.Pending(name) {
		return nil
	}
	var errs []error
	for i := range texts {
		if texts[i].State == "queued" {
			errs = append(errs, d.saveGive(&texts[i]))
		}
	}
	return errors.Join(errs...)
}

// give counts one send of t and starts the wait for its sign.
func (d *Delivery) give(t *store.Text) {
	t.State, t.Sends = "given", t.Sends+1
	t.GivenAt, t.WaitFrom = d.d.Now(), d.d.Now()
}

// restartTexts drops the plain notes of the session, which speak of the old session.
// It gives each stored message and typed text arrival.MaxSends gives again, also a lost one.
// A new conversation does not hold an earlier text, so sfy needs the sends again.
// A resumed one may hold it, and then the sign of the text settles it.
func (d *Delivery) restartTexts(name string) {
	texts, err := d.d.Mailbox.Texts(name)
	if err != nil {
		d.logf("reading the texts of %s failed: %v", name, err)
		return
	}
	var notes []string
	for _, t := range texts {
		if t.Kind == "note" {
			notes = append(notes, t.ID)
			continue
		}
		t.Sends = 0
		if t.State == "lost" {
			t.State, t.WaitFrom, t.LostAt = "given", time.Time{}, time.Time{}
		}
		if err := d.d.Mailbox.SaveText(t); err != nil {
			d.logf("storing the text %s of %s failed: %v", t.ID, name, err)
		}
	}
	if len(notes) == 0 {
		return
	}
	if err := d.d.Mailbox.DropTexts(name, notes); err != nil {
		d.logf("dropping the notes of %s failed: %v", name, err)
		return
	}
	d.logf("dropped %d notes of %s at its start", len(notes), name)
}

// checkSigns asks the provider which texts of the session arrived, and takes the next step for each.
// down is true for a lead that is not alive.
func (d *Delivery) checkSigns(name string, s *session, down bool) error {
	if d.d.Channel == nil {
		return nil
	}
	texts, err := d.d.Mailbox.Texts(name)
	if err != nil || len(texts) == 0 {
		return err
	}
	errs := []error{d.promoteDrained(name, texts)}
	unread, err := d.d.Mailbox.Unread(name)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	ids := make([]string, len(texts))
	for i, t := range texts {
		ids[i] = t.ID
	}
	signs := d.d.Channel.Signs(name, ids)
	for i, t := range texts {
		isUnread := slices.ContainsFunc(unread, func(m store.Message) bool { return m.ID == t.ID })
		step := arrival.Next(t, signs[i], isUnread, s.waitedAt, d.d.Now())
		errs = append(errs, d.doStep(s, down, t, signs[i], step))
	}
	return errors.Join(errs...)
}

// dropTrackedTakes drops each due take when the provider can tell about every text of it.
// Each of those texts arrived or gets sent again by the arrival wait, so sfy does not type the take.
// A guarded session gets no send again, so it keeps every take.
func (d *Delivery) dropTrackedTakes(name string, s *session) {
	if s.guarded {
		return
	}
	s.due = slices.DeleteFunc(s.due, func(t take) bool {
		if d.d.Channel == nil || len(t.ids) == 0 {
			return false
		}
		return !slices.ContainsFunc(d.d.Channel.Signs(name, t.ids), func(sign arrival.Sign) bool {
			return sign.State == arrival.CannotTell
		})
	})
}

// doStep does the step that arrival.Next named for t, whose sign is sign.
func (d *Delivery) doStep(s *session, down bool, t store.Text, sign arrival.Sign, step arrival.Step) error {
	switch step {
	case arrival.Settle:
		d.countArrival(s, t)
		return d.settle(t)
	case arrival.Fallback:
		return d.fallback(s, t, sign.Why)
	case arrival.Drop:
		if t.State == "lost" && t.Kind != "message" {
			d.logf("lost %s text %s to %s dropped after 24 hours", t.Kind, t.ID, t.To)
		}
		return d.d.Mailbox.DropTexts(t.To, []string{t.ID})
	case arrival.Hold:
		t.WaitFrom = d.d.Now()
		return d.d.Mailbox.SaveText(t)
	case arrival.Resend:
		switch t.Kind {
		case "note":
			return d.resendNote(t)
		case "typed":
			return d.resendText(down, t)
		}
		return d.resendMessage(s, down, t)
	case arrival.GiveUp:
		return d.giveUp(s, t)
	}
	return nil
}

// countArrival starts the count of lost texts again, because t arrived.
// The guard ends only for a text that became lost or left the note file under the guard.
func (d *Delivery) countArrival(s *session, t store.Text) {
	s.lostInRow = 0
	if s.guarded && (t.Guarded || t.State == "lost") {
		s.guarded = false
		d.logf("text %s arrived at %s, so sfy waits for signs again", t.ID, t.To)
	}
}

// fallback counts t as delivered, because the provider cannot tell, and says so once in the log.
func (d *Delivery) fallback(s *session, t store.Text, why string) error {
	if !s.cannotTellLogged {
		d.logf("sfy cannot tell whether texts reach %s: %s. It counts each given text as delivered.", t.To, why)
		s.cannotTellLogged = true
	}
	return d.settle(t)
}

// settle counts the message of t as delivered and removes t.
func (d *Delivery) settle(t store.Text) error {
	if t.State == "lost" {
		d.logf("text %s to %s arrived late", t.ID, t.To)
	}
	if err := d.d.Mailbox.MarkRead(t.To, []string{t.ID}); err != nil {
		return err
	}
	return d.d.Mailbox.DropTexts(t.To, []string{t.ID})
}

// resendMessage sends the message of t again, on the same entry.
// It puts the message in the note file, or else types the new-message note when the pane can take it.
// When neither works, the entry stays given, so a later tick tries again.
func (d *Delivery) resendMessage(s *session, down bool, t store.Text) error {
	name := t.To
	if d.d.Holds(name) || (!down && !d.reachable(name)) {
		return nil
	}
	msgs, err := d.unreadMessage(name, t.ID)
	if err != nil {
		return err
	}
	if len(msgs) == 0 {
		return d.d.Mailbox.DropTexts(name, []string{t.ID})
	}
	// The entry stays given, so the send follows the pause and counts no try during it.
	if d.pauseHolds(msgs[0]) {
		return nil
	}
	// The entry says that this is a repeat before the hook can print it.
	t.State, t.Repeat = "queued", true
	if err := d.d.Mailbox.SaveText(t); err != nil {
		return err
	}
	if d.deliverMessages(name, msgs) {
		if s.hookedAt.IsZero() {
			s.hookedAt = d.d.Now()
		}
		d.logf("message %s queued again in the note file of %s: no sign that it arrived", t.ID, name)
		return nil
	}
	t.State = "given"
	sendErr := d.typeRepeatNote(s, down, &t)
	return errors.Join(sendErr, d.d.Mailbox.SaveText(t))
}

// resendNote gives the plain note again, on the same stored text. A session that is gone gets nothing, so a later tick tries again.
func (d *Delivery) resendNote(t store.Text) error {
	if !d.reachable(t.To) {
		return nil
	}
	t.Repeat = true
	_, err := d.giveNote(t)
	return d.ignoreGone(t.To, err)
}

// resendText holds the typed text of t again, on the same entry, so typeTexts types it as a repeat.
// A session that is not alive gets nothing, so the entry stays given and a later tick tries again.
func (d *Delivery) resendText(down bool, t store.Text) error {
	if down || !d.reachable(t.To) {
		return nil
	}
	t.State, t.Repeat = "held", true
	d.logf("text %s to %s held to be typed again: no sign that it arrived", t.ID, t.To)
	return d.d.Mailbox.SaveText(t)
}

// unreadMessage returns the unread message with id. The result is empty when the message was read or is gone.
func (d *Delivery) unreadMessage(name, id string) ([]store.Message, error) {
	unread, err := d.d.Mailbox.Unread(name)
	return slices.DeleteFunc(unread, func(m store.Message) bool { return m.ID != id }), err
}

// typeRepeatNote types the new-message note for the repeat of t, and counts it as a give when the send succeeds.
// It types nothing into the pane of a session that cannot take the note now.
func (d *Delivery) typeRepeatNote(s *session, down bool, t *store.Text) error {
	if down || d.HoldReason(t.To) != "" || !s.takesTypedNote() {
		return nil
	}
	s.waiting, s.hookSince = false, false
	if err := d.d.Panes.Send(t.To, newMessageNote); err != nil {
		return d.ignoreGone(t.To, err)
	}
	d.give(t)
	d.logf("note typed to %s: no sign that message %s arrived", t.To, t.ID)
	return nil
}

// giveUp makes t lost, so sfy sends it nothing more. Its message stays unread.
func (d *Delivery) giveUp(s *session, t store.Text) error {
	t.State, t.LostAt = "lost", d.d.Now()
	if err := d.d.Mailbox.SaveText(t); err != nil {
		return err
	}
	d.logf("text %s to %s did not arrive after %d sends", t.ID, t.To, t.Sends)
	s.lostInRow++
	if !s.guarded && s.lostInRow >= lostLimit {
		s.guarded = true
		d.logf("sfy saw no text arrive at %s after %d lost texts, so it counts given texts as delivered", t.To, lostLimit)
	}
	if d.d.GaveUp != nil {
		d.d.GaveUp(t)
	}
	return nil
}
