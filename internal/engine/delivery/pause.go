package delivery

// This file decides which stored messages sfy may give a session on its own. A paused session gets only the words of the operator.

import (
	"slices"
	"strings"

	"github.com/JacobJNilsson/simple-factory/internal/store"
)

const (
	// PauseNoteID ends the id of the message that says that a pause began, so it reaches the paused lead.
	PauseNoteID = "-pause"
	// WaitedID ends the id of a message that arrived for the paused lead. sfy never gives it, so it waits for sfy inbox.
	WaitedID = "-waited"
)

// passesPause reports whether m reaches a paused session.
func passesPause(m store.Message) bool {
	return m.From == operator || strings.HasSuffix(m.ID, PauseNoteID)
}

// pauseHolds reports whether a pause keeps m from its receiver for now.
func (d *Delivery) pauseHolds(m store.Message) bool {
	return d.d.Paused(m.To) && !passesPause(m)
}

// Givable returns the messages that sfy may give their receiver now. It may change msgs.
// The receiver can read the other messages with sfy inbox.
func (d *Delivery) Givable(msgs []store.Message) []store.Message {
	return slices.DeleteFunc(msgs, func(m store.Message) bool {
		return strings.HasSuffix(m.ID, WaitedID) || d.pauseHolds(m)
	})
}

// inboxPart returns the messages of msgs that sfy inbox prints now, and how many it keeps for later.
// A paused lead first gets only the messages that reach it during a pause, so a wake does not give it the others.
// The next sfy inbox prints all of them.
func (d *Delivery) inboxPart(name string, msgs []store.Message) ([]store.Message, int) {
	if name != lead || !d.d.Paused(name) {
		return msgs, 0
	}
	s := d.session(name)
	passing := slices.DeleteFunc(slices.Clone(msgs), func(m store.Message) bool { return !passesPause(m) })
	// A printed message stays unread until its sign of arrival, so the read state cannot tell that the lead had it.
	if !slices.ContainsFunc(passing, func(m store.Message) bool { return !slices.Contains(s.printed, m.ID) }) {
		return msgs, 0
	}
	s.printed = messageIDs(passing)
	return passing, len(msgs) - len(passing)
}

// allPassPause reports whether ids is not empty and each id names an unread message that reaches a paused session.
func (d *Delivery) allPassPause(name string, ids []string) bool {
	unread, err := d.d.Mailbox.Unread(name)
	if err != nil {
		d.logf("reading the messages of %s failed: %v", name, err)
		return false
	}
	passing := messageIDs(slices.DeleteFunc(unread, func(m store.Message) bool { return !passesPause(m) }))
	return len(ids) > 0 && !slices.ContainsFunc(ids, func(id string) bool { return !slices.Contains(passing, id) })
}
