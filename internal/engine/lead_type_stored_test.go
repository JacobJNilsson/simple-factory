package engine_test

// These tests check what a new sfy process does with the lead: with the texts of sfy lead type, and with messages.
// sfy types no text that is too long for one send, so that it never blocks a later text.

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

func TestAfterAKillAHeldTextIsTypedOnceTheDialogCloses(t *testing.T) {
	v := newEnv(t)
	mustOK(t, v.run("lead", "", "hook permission", "Bash: ls"))
	mustOK(t, v.run("", "", "lead type", "Web: held"))

	v.restart(v.st)
	v.tick(t)
	whileOpen := slices.Clone(v.l.sent)
	mustOK(t, v.run("lead", "", "hook tool-done", ""))
	v.tick(t)

	got := unmarked(v.l.sent)
	if want := []string{"lead: Web: held"}; len(whileOpen) != 0 || !slices.Equal(got, want) {
		t.Fatalf("typed %q while the dialog was open, then %q", whileOpen, got)
	}
}

// No hook reports anything to the new process, so the missing marker alone says that the lead shows no dialog.
func TestAfterARestartAnIdleLeadGetsItsNotesWithoutAHookReport(t *testing.T) {
	v := newEnv(t)
	mustOK(t, v.run("", "", "send", "", "lead", "hello"))

	v.restart(v.st)
	v.clock.now = v.clock.now.Add(5 * time.Minute)
	v.tick(t)

	if want := []string{"lead: New message. Run: sfy inbox"}; !slices.Equal(v.l.sent, want) {
		t.Fatalf("typed %q, want %q", v.l.sent, want)
	}
}

func TestAPermissionReportWithoutAMarkerStillHoldsTheText(t *testing.T) {
	v := newEnv(t)
	mustOK(t, v.run("lead", "", "hook permission", "Bash: ls", protocol.Unmarked))
	// env.run stands in for a hook command whose write works, so the marker goes again.
	if err := v.st.SetDialog(protocol.Lead, false); err != nil {
		t.Fatal(err)
	}

	mustOK(t, v.run("", "", "lead type", "Web: held"))

	if len(v.l.sent) != 0 {
		t.Fatalf("typed %q", v.l.sent)
	}
}

// tmux refuses a send of about 16 KiB, so such a text must not stay held in front of later texts.
func TestLeadTypeSendsATextTooLongToTypeAsAMessage(t *testing.T) {
	v := newEnv(t)
	// The note file takes the message, so sfy types no new-message note.
	v.ch.canDeliver = true
	mustOK(t, v.run("lead", "", "hook idle", ""))
	long := strings.Repeat("a", 16<<10)

	a := v.run("", "", "lead type", long)
	mustOK(t, v.run("", "", "lead type", "Web: short"))

	mustOK(t, a)
	if want := "The text is too long to type, so sfy sent it to the lead as a message from the operator."; a.Text != want {
		t.Fatalf("answer %q, want %q", a.Text, want)
	}
	msgs := v.inbox(t, "lead")
	if len(msgs) != 1 || msgs[0].From != "operator" || msgs[0].Body != long {
		t.Fatalf("lead inbox holds %d messages", len(msgs))
	}
	got := unmarked(v.l.sent)
	if want := []string{"lead: Web: short"}; !slices.Equal(got, want) {
		t.Fatalf("typed %d lines, want the short text only", len(got))
	}
}
