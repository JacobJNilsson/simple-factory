package workspace_test

// PushedSHA reads the task branch at the recorded push URL and in sfy's git folder, so sfy can check the worker's push.

import "testing"

func TestPushedSHAReadsTheBranchAtThePushURLAndTheLocalTip(t *testing.T) {
	tests := []struct {
		name string
		push bool
	}{
		{"after the push", true},
		{"before the push", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ws, tk, dir := pushTask(t)
			tip := git(t, dir, "rev-parse", "HEAD")
			wantRemote := ""
			if tt.push {
				git(t, dir, "push", "-q", tk.PushURL, "HEAD:refs/heads/sfy/t1")
				wantRemote = tip
			}

			remote, local, err := ws.PushedSHA(tk)

			if err != nil || remote != wantRemote || local != tip {
				t.Errorf("PushedSHA() = %q, %q, %v, want %q, %q, nil", remote, local, err, wantRemote, tip)
			}
		})
	}
}
