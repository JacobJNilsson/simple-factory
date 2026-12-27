package delivery_test

// These tests check that a new sfy process types nothing into a session whose dialog marker is set.
// Typed input ends with Enter, which would pick an answer in the dialog.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/arrival"
	"github.com/JacobJNilsson/simple-factory/internal/engine/delivery"
	"github.com/JacobJNilsson/simple-factory/internal/store"
)

// hooked is a Delivery whose reports first set or remove the dialog marker, as the hook command does.
// A test calls the embedded Delivery to apply an old report after a newer dialog opened.
type hooked struct {
	*delivery.Delivery
	st store.Store
}

func (h hooked) mark(name string, open bool) {
	if err := h.st.SetDialog(name, open); err != nil {
		panic(err)
	}
}

func (h hooked) Prompted(name string) { h.mark(name, true); h.Delivery.Prompted(name) }
func (h hooked) Busy(name string)     { h.mark(name, false); h.Delivery.Busy(name) }
func (h hooked) ToolDone(name string) { h.mark(name, false); h.Delivery.ToolDone(name) }
func (h hooked) Idle(name string) error {
	h.mark(name, false)
	return h.Delivery.Idle(name)
}

func (h hooked) TurnEnded(name, reminder string) error {
	h.mark(name, false)
	return h.Delivery.TurnEnded(name, reminder)
}

// Every path that types runs in a new process while the dialog is open, and runs again after the dialog closed.
func TestANewProcessTypesNothingUntilTheDialogCloses(t *testing.T) {
	const worker = "worker-t1"
	// lateTurnEnd applies a turn end that the hook reported before the dialog opened.
	lateTurnEnd := func(r *rig) {
		if err := r.d.Delivery.TurnEnded(worker, ""); err != nil {
			r.t.Fatal(err)
		}
	}
	note := func(r *rig) {
		if outcome, err := r.d.Note(worker, "a note"); err != nil || outcome != delivery.Held {
			r.t.Fatalf("Note: %v %v", outcome, err)
		}
	}
	tests := []struct {
		name string
		// before runs in the old process, and after runs in the new one.
		before, after func(r *rig)
		// closed is the report that follows the dialog, when a tick alone types nothing.
		closed func(r *rig)
		want   string
	}{
		{name: "new-message note at a resend", before: func(r *rig) { r.store(worker, "hi") }, want: "New message."},
		{name: "new-message note after the hook left the message", after: func(r *rig) {
			r.ch.canDeliver = true
			lateTurnEnd(r)
			r.message(worker, "hi")
		}, want: "New message."},
		{name: "restart line", after: func(r *rig) {
			if err := r.d.Restarted(worker, "sfy restarted."); err == nil {
				r.t.Fatal("Restarted hides that it typed nothing")
			}
		}, closed: func(r *rig) {
			if err := r.d.Restarted(worker, "sfy restarted."); err != nil {
				r.t.Fatal(err)
			}
		}, want: "sfy restarted."},
		{name: "held plain note at a tick", before: note, want: "a note"},
		{name: "plain note to a session that waits", after: func(r *rig) { lateTurnEnd(r); note(r) }, want: "a note"},
		{name: "text of the operator at a tick", before: func(r *rig) {
			if _, err := r.d.Text(worker, "Web: x"); err != nil {
				r.t.Fatal(err)
			}
		}, want: "Web: x"},
		{name: "taken text that started no turn", after: func(r *rig) { r.d.Took(worker, "taken") }, want: "taken"},
		{name: "repeat of a message without a sign", before: func(r *rig) {
			r.ch.canTell = true
			r.ch.signs["000001"] = arrival.Sign{State: arrival.NotYet}
			r.store(worker, "hi")
			if _, err := r.d.Inbox(worker); err != nil {
				r.t.Fatal(err)
			}
		}, want: "New message."},
		{name: "slash command", after: func(r *rig) {
			lateTurnEnd(r)
			if outcome, err := r.d.Command(worker, "/effort high"); err != nil || outcome != delivery.Held {
				r.t.Fatalf("Command: %v %v", outcome, err)
			}
			lateTurnEnd(r)
		}, closed: func(r *rig) { r.turnEnded(worker) }, want: "/effort high"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.d.mark(worker, true)
			if tc.before != nil {
				tc.before(r)
			}
			r.restart()
			if tc.after != nil {
				tc.after(r)
			}
			ticks := func() {
				for range 3 {
					r.advance(max(5*time.Minute, arrival.Wait))
					r.tick(worker)
				}
			}
			ticks()
			r.wantNothingTyped()

			r.d.mark(worker, false)
			if tc.closed != nil {
				tc.closed(r)
			}
			r.tick(worker)
			r.tick(worker)

			if got := unmarked(r.panes.sent); len(got) != 1 || !strings.Contains(got[0], tc.want) {
				t.Fatalf("typed %q, want one send with %q", got, tc.want)
			}
		})
	}
}

func TestAMarkerThatCannotBeReadCountsAsAnOpenDialog(t *testing.T) {
	r := newRig(t)
	// A file in place of the session folder makes each read of the marker fail.
	dir := r.dir
	if err := os.MkdirAll(filepath.Join(dir, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sessions", "lead"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	outcome, err := r.d.Text("lead", "Web: x")

	if err != nil || outcome != delivery.Held || len(r.panes.sent) != 0 || !strings.Contains(r.log.String(), "dialog marker of lead") {
		t.Fatalf("outcome %v, error %v, typed %q, log %q", outcome, err, r.panes.sent, r.log.String())
	}
}

// The hook command could not write the marker, so only its report says that a dialog is open.
func TestAnUnmarkedDialogStaysOpenUntilTheNextReport(t *testing.T) {
	r := newRig(t)
	r.d.Unmarked("lead")

	held, err := r.d.Text("lead", "Web: x")
	r.d.Busy("lead")

	if err != nil || held != delivery.Held {
		t.Fatalf("Text: %v %v", held, err)
	}
	r.wantTypedUnmarked("lead: Web: x")
}

// No hook reports these three, so sfy removes the marker itself.
func TestAStartAnEndAndAnInterruptRemoveTheMarker(t *testing.T) {
	cases := map[string]func(d hooked, name string){
		"start":     func(d hooked, name string) { d.Starting(name) },
		"end":       func(d hooked, name string) { d.Ended(name) },
		"interrupt": func(d hooked, name string) { d.Interrupted(name) },
	}
	for name, do := range cases {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.d.mark("lead", true)

			do(r.d, "lead")

			if open, err := r.st.DialogOpen("lead"); open || err != nil {
				t.Fatalf("dialog open %v, error %v", open, err)
			}
		})
	}
}
