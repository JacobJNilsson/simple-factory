package delivery_test

// These tests check the rule for the operator's text: sfy types it at once.
// It holds the text only while a dialog is open or a started session has sent no hook. It types held texts in the order sent.

import (
	"errors"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/engine/delivery"
)

func TestTextDuringATurn(t *testing.T) {
	tests := []struct {
		name  string
		state func(r *rig)
		want  delivery.Outcome
		typed []string
	}{
		{"turn runs", func(r *rig) { r.d.Busy("lead") }, delivery.TypedIntoTurn, []string{"lead: Web: x"}},
		{"turn runs, hook text queued", func(r *rig) {
			r.ch.canDeliver = true
			r.d.Busy("lead")
			r.message("lead", "hi")
		}, delivery.TypedIntoTurn, []string{"lead: Web: x"}},
		{"prompt open", func(r *rig) { r.d.Busy("lead"); r.d.Prompted("lead") }, delivery.Held, nil},
		{"prompt, then a tool call starts", func(r *rig) { r.d.Busy("lead"); r.d.Prompted("lead"); r.d.Working("lead") }, delivery.Held, nil},
		{"prompt, then a new prompt", func(r *rig) { r.d.Busy("lead"); r.d.Prompted("lead"); r.d.Busy("lead") }, delivery.TypedIntoTurn, []string{"lead: Web: x"}},
		{"prompt approved, tool finished", func(r *rig) { r.d.Busy("lead"); r.d.Prompted("lead"); r.d.ToolDone("lead") }, delivery.TypedIntoTurn, []string{"lead: Web: x"}},
		{"prompt, then turn ended", func(r *rig) { r.d.Busy("lead"); r.d.Prompted("lead"); r.turnEnded("lead") }, delivery.Given, []string{"lead: Web: x"}},
		{"unknown state", func(*rig) {}, delivery.Given, []string{"lead: Web: x"}},
		{"interrupted", func(r *rig) { r.d.Busy("lead"); r.d.Interrupted("lead") }, delivery.Given, []string{"lead: Web: x"}},
		{"starting", func(r *rig) { r.d.Starting("lead") }, delivery.Held, nil},
		{"a command waits", func(r *rig) {
			r.d.Busy("lead")
			if _, err := r.d.Command("lead", "/model opus"); err != nil {
				r.t.Fatal(err)
			}
		}, delivery.TypedIntoTurn, []string{"lead: Web: x"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			tc.state(r)
			before := len(r.panes.sent)

			outcome, err := r.d.Text("lead", "Web: x")

			if err != nil || outcome != tc.want {
				t.Fatalf("outcome %v, err %v", outcome, err)
			}
			if got := r.panes.sent[before:]; len(got) != len(tc.typed) || (len(got) > 0 && got[0] != tc.typed[0]) {
				t.Fatalf("typed %q, want %q", got, tc.typed)
			}
		})
	}
}

func TestTwoTextsDuringOneTurnAreBothTypedInOrder(t *testing.T) {
	r := newRig(t)
	r.d.Busy("lead")

	for _, text := range []string{"Web: one", "Web: two"} {
		if outcome, err := r.d.Text("lead", text); err != nil || outcome != delivery.TypedIntoTurn {
			t.Fatalf("outcome %v, err %v", outcome, err)
		}
	}

	r.wantTyped("lead: Web: one", "lead: Web: two")
}

func TestTextsHeldAtADialogAreAllTypedInOrderWhenItCloses(t *testing.T) {
	tests := []struct {
		name  string
		close func(r *rig)
	}{
		{"a new prompt", func(r *rig) { r.d.Busy("lead") }},
		{"the tool call finished", func(r *rig) { r.d.ToolDone("lead") }},
		{"the turn ended", func(r *rig) { r.turnEnded("lead") }},
		{"the session is idle", func(r *rig) { r.idle("lead") }},
		{"sfy interrupted the turn", func(r *rig) { r.d.Interrupted("lead"); r.tick("lead") }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.d.Prompted("lead")
			if _, err := r.d.Command("lead", "/model opus"); err != nil {
				t.Fatal(err)
			}
			for _, text := range []string{"Web: one", "Web: two", "Web: three"} {
				if _, err := r.d.Text("lead", text); err != nil {
					t.Fatal(err)
				}
			}
			r.tick("lead")
			r.wantNothingTyped()

			tc.close(r)

			r.wantTyped("lead: Web: one", "lead: Web: two", "lead: Web: three")
			if !strings.Contains(r.log.String(), "text held for lead: a permission prompt or a question is open\n") {
				t.Fatalf("log %q", r.log.String())
			}
			// The held command waits for a turn end of its own.
			r.turnEnded("lead")
			r.wantTyped("lead: Web: one", "lead: Web: two", "lead: Web: three", "lead: /model opus")
		})
	}
}

func TestAHeldTextThatFailsToSendAtAHookIsLoggedWithoutItsText(t *testing.T) {
	r := newRig(t)
	r.d.Prompted("lead")
	if _, err := r.d.Text("lead", "Web: secret"); err != nil {
		t.Fatal(err)
	}
	r.panes.sendErr = errors.New("no pane")

	r.d.Busy("lead")

	got := r.log.String()
	if !strings.Contains(got, "typing a held text to lead failed: no pane\n") || strings.Contains(got, "secret") {
		t.Fatalf("log %q", got)
	}
}

func TestTheFirstHookOfAStartedSessionTypesTheHeldTexts(t *testing.T) {
	tests := []struct {
		name string
		hook func(r *rig)
	}{
		{"a prompt", func(r *rig) { r.d.Busy("lead") }},
		{"a tool call starts", func(r *rig) { r.d.Working("lead") }},
		{"a tool call finished", func(r *rig) { r.d.ToolDone("lead") }},
		{"the note hook took text", func(r *rig) { r.d.Took("lead", "From sfy:\nhi") }},
		{"the turn ended", func(r *rig) { r.turnEnded("lead") }},
		{"the session is idle", func(r *rig) { r.idle("lead") }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			// The lead died at a permission prompt, and sfy starts it again.
			r.d.Prompted("lead")
			r.d.Starting("lead")
			if _, err := r.d.Text("lead", "Web: early"); err != nil {
				t.Fatal(err)
			}
			r.wantNothingTyped()

			tc.hook(r)

			r.wantTyped("lead: Web: early")
		})
	}
}
