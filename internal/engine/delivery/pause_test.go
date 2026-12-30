package delivery_test

import (
	"testing"
	"time"
)

// A plain note that sfy held before a pause, such as a report reminder, waits for the end of the pause.
func TestAHeldNoteWaitsWhileItsSessionIsPaused(t *testing.T) {
	r := newRigWith(t, 4*time.Second, false)
	paused := false
	r.deps.Paused = func(string) bool { return paused }
	r.restart()
	r.d.Busy(worker)
	if _, err := r.d.Note(worker, "Report."); err != nil {
		t.Fatal(err)
	}

	paused = true
	r.turnEnded(worker)
	r.idle(worker)
	r.advance(time.Hour)
	r.tick(worker)
	r.wantNothingTyped()
	// A slash command of the operator does not wait behind the held note.
	_, err := r.d.Command(worker, "/compact")
	if err != nil {
		t.Fatal(err)
	}
	r.wantTyped(worker + ": /compact")

	paused = false
	r.turnEnded(worker)

	r.wantTypedUnmarked(worker+": /compact", worker+": Report.")
}
