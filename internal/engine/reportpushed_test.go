package engine_test

// sfy report pushed approves a task only when the branch at the push URL is at the task branch's tip.
// A refused report leaves the task waiting for the push.

import (
	"errors"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/task"
)

func TestReportPushedNeedsTheRemoteAtTheBranchTip(t *testing.T) {
	tests := []struct {
		name, remote, local string
		err                 error
		mention             string
		state               task.State
		lease               string
	}{
		{"remote at the tip", "abc123", "abc123", nil, "", task.Approved, "abc123"},
		{"remote at another sha", "old456", "abc123", nil, "is at old456, but the task branch is at abc123", task.Review, ""},
		{"remote lacks the branch", "", "abc123", nil, "has no branch feat/t1-title", task.Review, ""},
		{"lookup fails", "", "", errors.New("ls-remote: connection refused"), "connection refused", task.Review, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newEnv(t)
			v.waitsToPush(t)
			v.ws.remoteTip, v.ws.localTip, v.ws.tipErr = tt.remote, tt.local, tt.err

			a := v.run("worker-t1", "t1", "report pushed", "Pushed.")

			if tt.mention == "" {
				mustOK(t, a)
			} else {
				mustFail(t, a, tt.mention)
			}
			if tk := v.state(t, "t1"); tk.State != tt.state || tk.Lease != tt.lease || tk.Pushing != (tt.state == task.Review) {
				t.Errorf("task is %s, pushing %v, lease %q, want %s and lease %q", tk.State, tk.Pushing, tk.Lease, tt.state, tt.lease)
			}
		})
	}
}
