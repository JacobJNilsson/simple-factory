package engine_test

// When sfy starts, it resumes each worker that waits at its push step with the push note, and leaves every other task alone.

import (
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/task"
)

func TestRenewPushNotesResumesAWaitingWorker(t *testing.T) {
	tests := []struct {
		name string
		// state and pushing replace the fields of the task that waits at its push step.
		state   task.State
		pushing bool
		resumes int
	}{
		{"waits at the push step", task.Review, true, 1},
		{"build round", task.Working, false, 0},
		{"held", task.Held, false, 0},
		{"escalated", task.Escalated, true, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newEnv(t)
			v.passedReview(t)
			tk := v.state(t, "t1")
			tk.State, tk.Pushing = tt.state, tt.pushing
			mustSave(t, v, tk)
			before := len(v.resumes())

			err := v.e.RenewPushNotes()
			if err != nil {
				t.Fatal(err)
			}

			got := v.resumes()[before:]
			if len(got) != tt.resumes {
				t.Fatalf("resumes %+v, want %d", got, tt.resumes)
			}
			want := "Task t1 waits for your push. sfy push no longer exists, and your settings now allow git push. " + pushNow + " feat/t1-title,"
			if tt.resumes == 1 && (got[0].Name != "worker-t1" || !strings.HasPrefix(got[0].ResumePrompt, want)) {
				t.Errorf("resumed %s with %q, want worker-t1 with a prompt that starts with %q", got[0].Name, got[0].ResumePrompt, want)
			}
			if after := v.state(t, "t1"); after.State != tk.State || after.Pushing != tk.Pushing {
				t.Errorf("task is %s, pushing %v, want %s, %v", after.State, after.Pushing, tk.State, tk.Pushing)
			}
		})
	}
}

// mustSave stores tk and fails the test on an error.
func mustSave(t *testing.T, v env, tk task.Task) {
	t.Helper()
	if err := v.st.Save(tk); err != nil {
		t.Fatal(err)
	}
}
