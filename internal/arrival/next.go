package arrival

import (
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/store"
)

// Step is what sfy does next with a stored text.
type Step int

// The steps of a stored text.
const (
	// None leaves the text as it is.
	None Step = iota
	// Settle counts the text as delivered and removes it.
	Settle
	// Fallback counts a given text as delivered without a sign, because the provider cannot tell.
	Fallback
	// Drop removes a text that sfy no longer looks for.
	Drop
	// Hold starts the wait again, because the text can still arrive without another send.
	Hold
	// Resend sends the text again.
	Resend
	// GiveUp makes the text lost.
	GiveUp
)

const (
	// sfy looks this long for a late arrival of a guarded text, a lost note or a lost typed text.
	keepWithoutSign = 24 * time.Hour
	// A session can drop a queued text and report nothing more, so a hold ends this long after the give.
	holdLimit = time.Hour
)

// Next returns the step for t, given the provider's sign of it.
// unread is true while the message of a message text is unread, and false for other kinds.
// waitedAt is the time of the session's last turn-end or idle report, and zero when sfy has none.
func Next(t store.Text, sign Sign, unread bool, waitedAt, now time.Time) Step {
	// The order of the cases matters, because the first one that matches decides.
	switch {
	case sign.State == Arrived:
		return Settle
	case t.State == "lost":
		return nextLost(t, unread, now)
	case t.Guarded && now.Sub(t.GivenAt) >= keepWithoutSign:
		return Drop
	case t.Guarded, t.State != "given":
		return None
	default:
		return nextGiven(t, sign, waitedAt, now)
	}
}

// nextGiven returns the step for a given text that is not guarded and has no sign of arrival.
func nextGiven(t store.Text, sign Sign, waitedAt, now time.Time) Step {
	switch {
	case sign.State == CannotTell:
		return Fallback
	case sign.Hold && !waitedAt.After(t.WaitFrom) && now.Sub(t.GivenAt) < holdLimit:
		return Hold
	case now.Sub(t.WaitFrom) < Wait:
		return None
	case t.Sends < MaxSends:
		return Resend
	default:
		return GiveUp
	}
}

// nextLost returns the step for a lost text that has no sign of arrival.
func nextLost(t store.Text, unread bool, now time.Time) Step {
	switch {
	case t.Kind == "message" && unread:
		// The entry stays, so the unread message never starts a new count of sends.
		return None
	case t.Kind == "message", now.Sub(t.LostAt) >= keepWithoutSign:
		return Drop
	default:
		return None
	}
}
