package engine_test

// These tests check which texts of sfy lead type become messages from the operator.
// sfy types no stored text while it does not know whether the lead shows a dialog, because the Enter after it could approve a tool call.
// sfy also types no text that is too long for one send, so that it never blocks a later text.

import (
	"slices"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/arrival"
)

// A new process does not know whether the lead shows a dialog, so it types nothing that the old one held.
func TestAfterAKillAHeldTextBecomesAMessageFromTheOperator(t *testing.T) {
	v := newEnv(t)
	mustOK(t, v.run("lead", "", "hook permission", "Bash: ls"))
	mustOK(t, v.run("", "", "lead type", "Web: held"))

	v.restart(v.st)
	v.tick(t)

	got := v.operatorMessages(t)
	texts, err := v.st.Texts("lead")
	if err != nil {
		t.Fatalf("Texts: %s", err)
	}
	if want := []string{"Web: held"}; !slices.Equal(got, want) || len(texts) != 0 || len(v.l.sent) != 0 {
		t.Fatalf("messages %q, stored texts %+v, typed %q", got, texts, v.l.sent)
	}
}

func TestARepeatThatComesDueAfterARestartNeedsAKnownDialogState(t *testing.T) {
	const repeat = arrival.Repeat + "\nWeb: x"
	tests := []struct {
		name, report    string
		typed, messages []string
	}{
		{name: "a tool call starts", report: "hook working", messages: []string{repeat}},
		{name: "the turn ended", report: "hook turn-ended", typed: []string{"lead: " + repeat}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := newEnv(t)
			v.ch.canDeliver, v.ch.canTell = true, true
			mustOK(t, v.run("lead", "", "hook idle", ""))
			mustOK(t, v.run("", "", "lead type", "Web: x"))
			v.restart(v.st)
			before := len(v.l.sent)

			mustOK(t, v.run("lead", "", tc.report, ""))
			v.clock.now = v.clock.now.Add(arrival.Wait)
			v.tick(t)

			messages := v.operatorMessages(t)
			typed := unmarked(v.l.sent[before:])
			if !slices.Equal(typed, tc.typed) || !slices.Equal(messages, tc.messages) {
				t.Fatalf("typed %q, messages %q", typed, messages)
			}
		})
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

// operatorMessages returns the bodies of the lead's unread messages from the operator.
func (v env) operatorMessages(t *testing.T) []string {
	t.Helper()
	var bodies []string
	for _, m := range v.inbox(t, "lead") {
		if m.From == "operator" {
			bodies = append(bodies, m.Body)
		}
	}
	return bodies
}
