// Package codex runs Codex sessions inside Codex's own Linux sandbox.
package codex

import (
	"github.com/JacobJNilsson/simple-factory/internal/arrival"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

type adapter struct {
	goos string
}

// Rules fills no slot, so the built-in prompts keep their neutral lines.
func (adapter) Rules(string) map[string]string { return nil }

// Resumes is false, because the adapter records no conversation.
func (adapter) Resumes(session.Spec) bool { return false }

// Ready is false, because no hook proves a start.
func (adapter) Ready(string) bool { return false }

// Deliver delivers nothing, so the core types the text.
func (adapter) Deliver(string, string, string) (bool, error) { return false, nil }

// DeliverNote delivers nothing, so the core types the note.
func (adapter) DeliverNote(string, string, string) (bool, error) { return false, nil }

// Stuck is false, because Deliver takes no text.
func (adapter) Stuck(string) bool { return false }

// Pending is false, because Deliver takes no text.
func (adapter) Pending(string) bool { return false }

// CanTell is false, because the adapter reads no transcript of Codex.
func (adapter) CanTell(string) (bool, string) {
	return false, "sfy cannot read what reaches a Codex session"
}

// Signs returns CannotTell for each id.
func (adapter) Signs(_ string, ids []string) []arrival.Sign {
	return make([]arrival.Sign, len(ids))
}

// Drain returns no text, because Deliver takes none.
func (adapter) Drain(string) (string, error) { return "", nil }

// TrustWarning is empty, because a session never trusts its folder.
func (adapter) TrustWarning(string) string { return "" }

// Trust changes nothing, because a session never trusts its folder.
func (adapter) Trust(string) error { return nil }

// RefusedCommand is false, because only the lead takes slash commands.
func (adapter) RefusedCommand(string) bool { return false }
