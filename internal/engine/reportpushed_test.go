package engine_test

// sfy report pushed approves a task on the worker's word, without a look at the remote.
// The lead's integration finds a missing push, because it finds no branch or pull request.

import (
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// waitsToPush runs a task with a repo and a recorded push URL through a passed review, so its worker waits to push.
func (v env) waitsToPush(t *testing.T) {
	t.Helper()
	v.ws.origin = recordedURL
	v.passedReview(t)
}

func TestReportPushedApprovesWithoutARemoteCheck(t *testing.T) {
	v := newEnv(t)
	v.waitsToPush(t)

	mustOK(t, v.run("worker-t1", "t1", "report pushed", "Pushed."))

	if tk := v.state(t, "t1"); tk.State != task.Approved || tk.Pushing || tk.Lease != "" {
		t.Errorf("task is %s, pushing %v, lease %q, want approved, not pushing and no lease", tk.State, tk.Pushing, tk.Lease)
	}
}
