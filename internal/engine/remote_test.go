package engine_test

// Only the lead and the operator set a task's push URL, with sfy task remote, and only after the remote answered.

import (
	"errors"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/task"
)

func TestTaskRemoteRefusesAndKeepsTheRecord(t *testing.T) {
	tests := []struct {
		name, agent string
		state       task.State
		// noRepo stores the task without a repo.
		noRepo     bool
		confirmErr error
		mention    string
	}{
		{"worker", "worker-t1", task.Working, false, nil, "worker"},
		{"reviewer", "review-t1-1", task.Working, false, nil, "reviewer"},
		{"bad URL", "lead", task.Working, false, errors.New("the URL starts with -"), "starts with -"},
		{"remote error", "lead", task.Working, false, errors.New("git ls-remote: exit status 128"), "ls-remote"},
		{"no repo", "lead", task.Working, true, nil, "no repo"},
		{"done", "lead", task.Done, false, nil, "done"},
		{"cancelled", "", task.Cancelled, false, nil, "cancelled"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newEnv(t)
			v.seedRepoTask(t, tt.state, recordedURL)
			if tt.noRepo {
				tk := v.state(t, "t1")
				tk.Repo = ""
				if err := v.st.Save(tk); err != nil {
					t.Fatal(err)
				}
			}
			v.ws.confirmErr = tt.confirmErr

			a := v.run(tt.agent, "t1", "task remote", "", "t1", "/srv/git/other.git")

			mustFail(t, a, tt.mention)
			if got := v.state(t, "t1").PushURL; got != recordedURL {
				t.Errorf("PushURL = %q, want %q", got, recordedURL)
			}
		})
	}
}

func TestTaskRemoteFillsOnlyAnEmptyLease(t *testing.T) {
	tests := []struct {
		name, lease, remoteSHA, wantLease string
	}{
		{"empty lease takes the remote sha", "", "abc123", "abc123"},
		{"empty lease stays empty without the remote branch", "", "", ""},
		{"recorded lease stays", "def456", "abc123", "def456"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newEnv(t)
			v.seedRepoTask(t, task.Escalated, "")
			tk := v.state(t, "t1")
			tk.Lease = tt.lease
			if err := v.st.Save(tk); err != nil {
				t.Fatal(err)
			}
			v.ws.confirmSHA = tt.remoteSHA

			mustOK(t, v.run("", "", "task remote", "", "t1", recordedURL))

			if got := v.state(t, "t1"); got.PushURL != recordedURL || got.Lease != tt.wantLease {
				t.Errorf("PushURL %q, Lease %q, want %q, %q", got.PushURL, got.Lease, recordedURL, tt.wantLease)
			}
		})
	}
}

func TestTaskRemotePrintsTheURLWithoutItsLogin(t *testing.T) {
	v := newEnv(t)
	v.seedRepoTask(t, task.Working, "")
	v.ws.confirmSHA = "abc123"

	a := v.run("lead", "", "task remote", "", "t1", "https://user:token@example.com/o/r.git")

	mustOK(t, a)
	want := "Task t1 pushes to https://example.com/o/r.git. Branch feat/x is at abc123 on that remote."
	if a.Text != want || strings.Contains(a.Text, "token") {
		t.Errorf("got %q, want %q", a.Text, want)
	}
}
