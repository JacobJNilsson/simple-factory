package engine_test

import (
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/pause"
)

func TestAPausedLeadGetsOneNoteAboutItsRestartsAfterTheResume(t *testing.T) {
	v := newEnv(t)
	v.ch.canDeliver = true
	paused := true
	restart := func(note string) {
		// The ids of a new engine sort by the time, so they need a later one.
		v.clock.now = v.clock.now.Add(time.Second)
		v.restart(v.st)
		v.e.SetPause(func() (pause.Pause, bool) { return pause.Pause{By: pause.Operator}, paused })
		mustOK(t, v.run("", "", "restarted", note))
		v.tick(t)
	}

	restart("sfy restarted.\nThe worker prompt file worker.md was changed.\nYour prompt changed.")
	restart("sfy restarted.\nThe definition did not change since the last start.")
	mustOK(t, v.run("", "", "send", "Are you there?", "lead"))

	if got := strings.Join(append(v.ch.delivered, v.l.sent...), "\n"); strings.Contains(got, "restarted") {
		t.Fatalf("the paused lead got %q", got)
	}

	paused = false
	v.tick(t)
	v.tick(t)

	got := strings.Join(append(v.ch.delivered, v.l.sent...), "\n")
	want := "lead: sfy restarted. The worker prompt file worker.md was changed. Your prompt changed.\n"
	if strings.Count(got, "restarted") != 1 || !strings.Contains(got, want) {
		t.Fatalf("after the resume the lead got %q, want %q once", got, want)
	}
}
