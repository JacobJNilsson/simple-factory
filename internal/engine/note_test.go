package engine_test

// The tests in this file check that a task keeps its worker's latest progress, done or pushed report as its note.
// The latest push report also stays as the task's pushed text, so a later round still shows the pull request.

import (
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// passedReview runs a task with a repo through a passed first review, so its worker waits to push.
func (v env) passedReview(t *testing.T) {
	t.Helper()
	v.firstReview(t)
	mustOK(t, v.run("review-t1-1", "t1", "verdict pass", "Good."))
}

// pushed runs a task with a repo through a passed review, and its worker reports the push of pull request 7.
func (v env) pushed(t *testing.T) {
	t.Helper()
	v.passedReview(t)
	mustOK(t, v.run("worker-t1", "t1", "report pushed", "Opened https://github.com/o/r/pull/7"))
}

func TestAWorkersReportBecomesTheTaskNote(t *testing.T) {
	const pr = "Opened https://github.com/o/r/pull/7"
	tests := []struct {
		name string
		// setup brings t1 to a state where its worker may send the report.
		setup      func(*env, *testing.T)
		command    string
		report     string
		wantNote   string
		wantPushed string
	}{
		{"progress", func(v *env, t *testing.T) { v.seed(t, task.Working, 0) }, "report progress", "half way", "half way", ""},
		{"done", func(v *env, t *testing.T) { v.seed(t, task.Working, 0) }, "report done", "All done.", "All done.", ""},
		{"done while the check runs", func(v *env, t *testing.T) { v.seedChecked(t, task.Working, 0) }, "report done", "All done.", "All done.", ""},
		{"pushed", func(v *env, t *testing.T) { v.passedReview(t) }, "report pushed", pr, pr, pr},
		{"an empty report keeps the old note", func(v *env, t *testing.T) {
			v.seed(t, task.Working, 0)
			mustOK(t, v.run("worker-t1", "t1", "report progress", "", "half way"))
		}, "report progress", "", "half way", ""},
		{"feedback and a later done keep the push", func(v *env, t *testing.T) {
			v.pushed(t)
			v.feedback(t, fix)
			v.tick(t)
		}, "report done", "Fixed.", "Fixed.", pr},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newEnv(t)
			tt.setup(&v, t)

			mustOK(t, v.run("worker-t1", "t1", tt.command, tt.report))

			if got := v.state(t, "t1"); got.Note != tt.wantNote || got.Pushed != tt.wantPushed {
				t.Fatalf("note %q, pushed %q, want %q, %q", got.Note, got.Pushed, tt.wantNote, tt.wantPushed)
			}
		})
	}
}
