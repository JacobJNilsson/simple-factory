package delivery_test

// These tests check the rule for the operator's text: sfy types it into a running turn unless a dialog is open,
// a command waits, or the state is unknown. Otherwise it follows the rules of commands.

import (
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
		{"prompt, then the queued text's hook", func(r *rig) { r.d.Busy("lead"); r.d.Prompted("lead"); r.d.Busy("lead") }, delivery.Held, nil},
		{"prompt approved, tool finished", func(r *rig) { r.d.Busy("lead"); r.d.Prompted("lead"); r.d.ToolDone("lead") }, delivery.TypedIntoTurn, []string{"lead: Web: x"}},
		{"prompt, then turn ended", func(r *rig) { r.d.Busy("lead"); r.d.Prompted("lead"); r.turnEnded("lead") }, delivery.Given, []string{"lead: Web: x"}},
		{"unknown state", func(*rig) {}, delivery.Held, nil},
		{"interrupted", func(r *rig) { r.d.Busy("lead"); r.d.Interrupted("lead") }, delivery.Held, nil},
		{"a command waits", func(r *rig) {
			r.d.Busy("lead")
			if _, err := r.d.Command("lead", "/model opus"); err != nil {
				r.t.Fatal(err)
			}
		}, delivery.Held, nil},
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

func TestATextHeldAtAPromptIsTypedAtTheNextTurnEnd(t *testing.T) {
	r := newRig(t)
	r.d.Busy("lead")
	r.d.Prompted("lead")
	if _, err := r.d.Text("lead", "Web: later"); err != nil {
		t.Fatal(err)
	}
	r.wantNothingTyped()

	r.turnEnded("lead")

	r.wantTyped("lead: Web: later")
}
