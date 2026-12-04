package engine_test

// A worker's session gets the one push command only while its task waits at the push step and may push.
// A pass whose push command sfy cannot build escalates the task and keeps the push wait, so a resume returns to the push.

import (
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/safegit"
	"github.com/JacobJNilsson/simple-factory/internal/task"
	"github.com/JacobJNilsson/simple-factory/internal/workspace"
)

func TestOnlyTheWorkerAtThePushStepGetsAPushCommand(t *testing.T) {
	tests := []struct {
		name string
		// change moves the task, or the process, away from a push that the worker may run.
		change func(t *testing.T, v env, tk *task.Task)
		want   string
	}{
		{"at the push step", func(*testing.T, env, *task.Task) {}, fakePushCommand},
		{"a build round", func(_ *testing.T, _ env, tk *task.Task) { tk.Pushing = false }, ""},
		{"a held task", func(_ *testing.T, _ env, tk *task.Task) { tk.Push = task.PushHold }, ""},
		{"a push agent without push = true", func(t *testing.T, v env, _ *task.Task) {
			v.setProcess(t, "[agents.worker.permissions]\npush = false\n")
		}, ""},
		{"a task without a repo", func(_ *testing.T, _ env, tk *task.Task) { tk.Repo = "" }, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newWakeEnv(t, wakeAll)
			v.passedReview(t)
			tk := v.state(t, "t1")
			tt.change(t, v, &tk)
			mustSave(t, v, tk)
			v.l.dead = map[string]bool{"worker-t1": true}

			mustOK(t, v.run("lead", "", "send", "", "worker-t1", "hello"))
			v.tick(t)

			woke := v.l.started[len(v.l.started)-1]
			if woke.Name != "worker-t1" || woke.ResumePrompt != wakeNote || woke.PushCommand != tt.want {
				t.Errorf("woke %s with %q and push command %q, want worker-t1 with the wake note and %q", woke.Name, woke.ResumePrompt, woke.PushCommand, tt.want)
			}
		})
	}
}

func TestAPassWithoutAPushCommandEscalatesAndKeepsThePushWait(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		mention string
	}{
		{"no push URL", &workspace.NoPushURLError{Task: "t1"}, "has no recorded push URL"},
		{"git link of another repo", &safegit.GitFileError{Dir: "/work/t1"}, "does not match its repo"},
		{"password in the URL", &workspace.PasswordURLError{Task: "t1"}, "cannot get a push command: the recorded push URL of task t1 holds a password"},
		{"word that a rule cannot hold", &safegit.RuleTextError{Word: "a(b", Reason: "holds ("}, "cannot get a push command: the push command cannot go into a permission rule"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newEnv(t)
			v.firstReview(t)
			v.ws.pushCommandErr = tt.err

			mustOK(t, v.run("review-t1-1", "t1", "verdict pass", "Good."))

			if tk := v.state(t, "t1"); tk.State != task.Escalated || !tk.Pushing || !strings.Contains(tk.Reason, tt.mention) {
				t.Errorf("task is %s, pushing %v, reason %q, want escalated and pushing", tk.State, tk.Pushing, tk.Reason)
			}
			if got := v.pushNotes(t); len(got) != 0 {
				t.Errorf("the worker got push notes %v, want none", got)
			}
			if got := v.resumes(); len(got) != 0 {
				t.Errorf("resumes %+v, want none", got)
			}
		})
	}
}
