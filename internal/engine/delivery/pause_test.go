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

	paused = false
	r.turnEnded(worker)

	r.wantTypedUnmarked(worker + ": Report.")
}
