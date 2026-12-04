package engine_test

// sfy push pushes the task branch for the worker that waits to push, and saves the pushed sha as the task's lease.
// A missing push URL and a workspace of another repo escalate the task, and a resume returns it to the push.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/safegit"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// waitsToPush runs a task with a repo and a recorded push URL through a passed review, so its worker waits to push.
func (v env) waitsToPush(t *testing.T) {
	t.Helper()
	v.ws.origin = recordedURL
	v.passedReview(t)
}

func TestPushRefusesAndLeavesTheTask(t *testing.T) {
	tests := []struct {
		name, agent, mention string
		// setup changes the waiting task before the push.
		setup func(t *testing.T, v env)
	}{
		{"wrong session", "worker-t2", "own task", func(*testing.T, env) {}},
		{"no push wait", "worker-t1", "waits for no push", func(t *testing.T, v env) {
			tk := v.state(t, "t1")
			tk.Pushing = false
			mustSave(t, v, tk)
		}},
		{"hold", "worker-t1", "holds", func(t *testing.T, v env) {
			tk := v.state(t, "t1")
			tk.Push = task.PushHold
			mustSave(t, v, tk)
		}},
		{"no push permission", "worker-t1", "push = true", func(t *testing.T, v env) {
			v.setProcess(t, "[agents.worker.permissions]\npush = false\n")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newEnv(t)
			v.waitsToPush(t)
			tt.setup(t, v)
			before := v.state(t, "t1")

			mustFail(t, v.run(tt.agent, "t1", "push", ""), tt.mention)

			if v.ws.pushes != 0 {
				t.Errorf("Push ran %d times, want 0", v.ws.pushes)
			}
			if after := v.state(t, "t1"); after.State != before.State || after.Pushing != before.Pushing || after.Lease != before.Lease {
				t.Errorf("task is %s, pushing %v, lease %q, want %s, %v, %q", after.State, after.Pushing, after.Lease, before.State, before.Pushing, before.Lease)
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

func TestPushSavesThePushedShaAsTheLease(t *testing.T) {
	v := newEnv(t)
	v.waitsToPush(t)
	v.ws.pushSHA = "abc123"

	a := v.run("worker-t1", "t1", "push", "")

	mustOK(t, a)
	if !strings.Contains(a.Text, "at abc123. Run sfy report pushed") {
		t.Errorf("output %q lacks the sha and the next step", a.Text)
	}
	if tk := v.state(t, "t1"); tk.Lease != "abc123" || tk.State != task.Review || !tk.Pushing {
		t.Errorf("task is %s, pushing %v, lease %q, want review, true, abc123", tk.State, tk.Pushing, tk.Lease)
	}
}

func TestPushLeavesTheTaskOnARemoteError(t *testing.T) {
	v := newEnv(t)
	v.waitsToPush(t)
	v.ws.pushErr = errors.New("git push: rejected")

	mustFail(t, v.run("worker-t1", "t1", "push", ""), "rejected")

	if tk := v.state(t, "t1"); tk.Lease != "" || tk.State != task.Review || !tk.Pushing {
		t.Errorf("task is %s, pushing %v, lease %q, want review, true and no lease", tk.State, tk.Pushing, tk.Lease)
	}
}

func TestPushEscalatesAndAResumeReturnsToThePush(t *testing.T) {
	tests := []struct {
		name, origin, mention string
		pushErr               error
	}{
		{"no push URL", "", "has no recorded push URL", nil},
		{"wrong git link", recordedURL, "does not match its repo", &safegit.GitFileError{Dir: "/work/t1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newEnv(t)
			v.ws.origin = tt.origin
			v.passedReview(t)
			v.ws.pushErr = tt.pushErr

			mustFail(t, v.run("worker-t1", "t1", "push", ""), tt.mention)

			if tk := v.state(t, "t1"); tk.State != task.Escalated || !tk.Pushing || !strings.Contains(tk.Reason, tt.mention) {
				t.Fatalf("task is %s, pushing %v, reason %q, want escalated and pushing", tk.State, tk.Pushing, tk.Reason)
			}
			mustOK(t, v.run("lead", "", "task resume", "", "t1"))
			if tk := v.state(t, "t1"); tk.State != task.Review || !tk.Pushing {
				t.Errorf("task is %s, pushing %v after the resume, want review and pushing", tk.State, tk.Pushing)
			}
			r := v.resumes()
			if want := "Task t1 is resumed. " + pushNow + " feat/t1-title,"; !strings.HasPrefix(r[len(r)-1].ResumePrompt, want) {
				t.Errorf("resume prompt %q does not start with %q", r[len(r)-1].ResumePrompt, want)
			}
		})
	}
}

func TestPushRunsAgainAfterAFailedSave(t *testing.T) {
	v := newEnv(t)
	v.waitsToPush(t)
	v.ws.pushSHA = "abc123"
	taskDir := filepath.Join(v.home, "tasks", "t1")
	// The save fails because the task's folder cannot take new files.
	if err := os.Chmod(taskDir, 0o500); err != nil {
		t.Fatal(err)
	}

	if a := v.run("worker-t1", "t1", "push", ""); a.OK {
		t.Fatal("the failed save went unreported")
	}
	if err := os.Chmod(taskDir, 0o700); err != nil {
		t.Fatal(err)
	}
	mustOK(t, v.run("worker-t1", "t1", "push", ""))

	if tk := v.state(t, "t1"); v.ws.pushes != 2 || tk.Lease != "abc123" {
		t.Errorf("Push ran %d times and the lease is %q, want 2 and abc123", v.ws.pushes, tk.Lease)
	}
}
