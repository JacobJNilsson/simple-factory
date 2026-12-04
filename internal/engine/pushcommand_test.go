package engine_test

// After a passed review, sfy tells the worker to push the task branch with plain git push origin <branch>.
// A push agent without push = true gets a refusal instead.

import (
	"strings"
	"testing"
)

// TestThePassNoteNamesAPlainPush checks that a passed review tells the worker to push the task branch with plain git push.
func TestThePassNoteNamesAPlainPush(t *testing.T) {
	tests := []struct {
		name string
		// start runs task t1 to its first review.
		start func(t *testing.T, v env)
		// want is in the note, and lacks is not.
		want, lacks string
	}{
		{"a new branch", func(t *testing.T, v env) { v.firstReview(t) }, pushNow + " feat/t1-title,", "sfy asks for no push"},
		{"an existing branch", func(t *testing.T, v env) {
			v.ws.remoteSHA = "23da1c9"
			v.seedExisting(t, "")
			v.tick(t)
			mustOK(t, v.run("worker-t1", "t1", "report done", "Rebased."))
		}, pushNow + " chore/pr-branch,", "sfy asks for no push"},
		{"a push agent without push = true", func(t *testing.T, v env) {
			v.setProcess(t, "[agents.worker.permissions]\npush = false\n")
			v.firstReview(t)
		}, "sfy asks for no push", "git push origin"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newEnv(t)
			tt.start(t, v)

			mustOK(t, v.run("review-t1-1", "t1", "verdict pass", "Good."))

			r := v.resumes()
			if len(r) != 1 || r[0].Name != "worker-t1" || !strings.Contains(r[0].ResumePrompt, tt.want) || strings.Contains(r[0].ResumePrompt, tt.lacks) {
				t.Errorf("resumes %+v, want the worker with a note that names %q and not %q", r, tt.want, tt.lacks)
			}
		})
	}
}
