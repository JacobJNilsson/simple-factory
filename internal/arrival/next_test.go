package arrival_test

import (
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/arrival"
	"github.com/JacobJNilsson/simple-factory/internal/store"
)

// Next follows a table of rows, and the first row that matches the text and its sign decides the step.
func TestNext(t *testing.T) {
	at := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	arrived := arrival.Sign{State: arrival.Arrived}
	notYet := arrival.Sign{State: arrival.NotYet}
	inQueue := arrival.Sign{State: arrival.NotYet, Hold: true}
	cannotTell := arrival.Sign{State: arrival.CannotTell}
	lostMessage := store.Text{Kind: "message", State: "lost", Sends: 3, GivenAt: at, WaitFrom: at, LostAt: at}
	lostNote := store.Text{Kind: "note", State: "lost", Sends: 3, GivenAt: at, WaitFrom: at, LostAt: at}
	guarded := store.Text{Kind: "message", State: "given", Guarded: true, Sends: 1, GivenAt: at, WaitFrom: at}
	queued := store.Text{Kind: "message", State: "queued"}
	held := store.Text{Kind: "typed", State: "held"}
	given := store.Text{Kind: "message", State: "given", Sends: 1, GivenAt: at, WaitFrom: at}
	lastSend := store.Text{Kind: "message", State: "given", Sends: 3, GivenAt: at, WaitFrom: at}

	tests := []struct {
		name     string
		text     store.Text
		sign     arrival.Sign
		unread   bool
		waitedAt time.Time
		now      time.Time
		want     arrival.Step
	}{
		{name: "lost text arrives late", text: lostMessage, sign: arrived, unread: true, now: at.Add(time.Hour), want: arrival.Settle},
		{name: "unread lost message is never given up again", text: lostMessage, sign: notYet, unread: true, now: at.Add(48 * time.Hour), want: arrival.None},
		{name: "unread lost message stays unread when sfy cannot tell", text: lostMessage, sign: cannotTell, unread: true, now: at.Add(time.Hour), want: arrival.None},
		{name: "read lost message", text: lostMessage, sign: notYet, unread: false, now: at.Add(time.Hour), want: arrival.Drop},
		{name: "lost note after 24 hours", text: lostNote, sign: notYet, now: at.Add(24 * time.Hour), want: arrival.Drop},
		{name: "lost note after 23 hours", text: lostNote, sign: notYet, now: at.Add(23 * time.Hour), want: arrival.None},

		{name: "guarded text arrives", text: guarded, sign: arrived, unread: true, now: at.Add(time.Hour), want: arrival.Settle},
		{name: "guarded text after 24 hours", text: guarded, sign: notYet, unread: true, now: at.Add(24 * time.Hour), want: arrival.Drop},
		{name: "guarded text is not sent again", text: guarded, sign: notYet, unread: true, now: at.Add(time.Hour), want: arrival.None},

		{name: "queued text arrives", text: queued, sign: arrived, unread: true, now: at, want: arrival.Settle},
		{name: "given text when sfy cannot tell", text: given, sign: cannotTell, unread: true, now: at, want: arrival.Fallback},
		{name: "queued text when sfy cannot tell", text: queued, sign: cannotTell, unread: true, now: at, want: arrival.None},
		{name: "held text when sfy cannot tell", text: held, sign: cannotTell, now: at, want: arrival.None},
		{name: "queued text without a sign", text: queued, sign: notYet, unread: true, now: at, want: arrival.None},

		{name: "text in the queue of the session", text: given, sign: inQueue, unread: true, now: at.Add(30 * time.Minute), want: arrival.Hold},
		{name: "within the wait", text: given, sign: notYet, unread: true, now: at.Add(arrival.Wait - time.Second), want: arrival.None},
		{name: "after the wait", text: given, sign: notYet, unread: true, now: at.Add(arrival.Wait), want: arrival.Resend},
		{name: "after the wait of the last send", text: lastSend, sign: notYet, unread: true, now: at.Add(arrival.Wait), want: arrival.GiveUp},

		{name: "queued in a session that waited since, within the wait", text: given, sign: inQueue, unread: true, waitedAt: at.Add(time.Second), now: at.Add(time.Minute), want: arrival.None},
		{name: "queued in a session that waited since, after the wait", text: given, sign: inQueue, unread: true, waitedAt: at.Add(time.Second), now: at.Add(arrival.Wait), want: arrival.Resend},
		{name: "queued for 1 hour in a session that never waited", text: given, sign: inQueue, unread: true, now: at.Add(time.Hour), want: arrival.Resend},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := arrival.Next(tc.text, tc.sign, tc.unread, tc.waitedAt, tc.now)

			if got != tc.want {
				t.Fatalf("Next = %d, want %d", got, tc.want)
			}
		})
	}
}
