package engine_test

// sfy checks the git link of a task's workspace before each shell agent command.
// A failed check runs no command and counts no round. The task escalates with a neutral message, and a resume lets the worker try again.

import (
	"errors"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/process"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

const mismatchReason = "The workspace of task t1 does not match its repo. Check the workspace, then run sfy task resume t1."

// routeProcess runs the shell branch route after the worker of the build list passes.
const routeProcess = `
[agents.route]
harness = "shell"
run = ["sh route.sh"]

[lists.build]
agents = ["worker"]

[lists.build.then]
pass = { agent = "route", to = ["land"] }
fail.route = "escalated"
`

// waitEscalated waits until task t1 escalates, because sfy reports a failed git link check on another goroutine.
func waitEscalated(t *testing.T, v env) task.Task {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		tk := v.state(t, "t1")
		if tk.State == task.Escalated {
			return tk
		}
		if time.Now().After(deadline) {
			t.Fatalf("task is %s, want escalated", tk.State)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAShellAgentGetsTheCheckedGitFolder(t *testing.T) {
	v := newEnv(t)
	v.seedGate(t, gateProcess)
	sc := &fakeShellChecker{}
	v.e.SetChecker(sc)
	v.ws.gitFolder = "/repo/.git/worktrees/t1"

	mustOK(t, v.run("worker-t1", "t1", "report done", "All done."))

	if len(sc.specs) != 1 || sc.specs[0].GitDir != "/repo/.git/worktrees/t1" {
		t.Fatalf("specs = %+v, want one with the git folder /repo/.git/worktrees/t1", sc.specs)
	}
}

func TestAWorkspaceThatFailsItsGitCheckEscalatesBeforeACommand(t *testing.T) {
	cases := []struct {
		name string
		// setup seeds task t1 and returns the checker that its commands go to.
		setup func(t *testing.T, v *env) *fakeChecker
		// command is the first command of the shell agent.
		command string
	}{
		{"a shell agent in a list", func(t *testing.T, v *env) *fakeChecker {
			return v.seedChecked(t, task.Working, 0)
		}, checkCommand},
		{"a shell branch", func(t *testing.T, v *env) *fakeChecker {
			fc := v.seedChecked(t, task.Working, 0)
			p, err := process.Parse("claude", process.SessionHarnesses(), routeProcess)
			if err != nil {
				t.Fatal(err)
			}
			v.e.SetProcess(p)
			return fc
		}, "sh route.sh"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := newEnv(t)
			fc := c.setup(t, &v)
			v.ws.gitFolderErr = errors.New("the git link does not match")

			mustOK(t, v.run("worker-t1", "t1", "report done", "All done."))

			if tk := waitEscalated(t, v); tk.Round != 0 || tk.Reason != mismatchReason {
				t.Fatalf("got round %d and reason %q, want round 0 and %q", tk.Round, tk.Reason, mismatchReason)
			}
			if len(fc.commands) != 0 {
				t.Fatalf("checker calls: %v, want none", fc.commands)
			}

			v.ws.gitFolderErr = nil
			mustOK(t, v.run("", "", "task resume", "", "t1"))
			mustOK(t, v.run("worker-t1", "t1", "report done", "All done."))

			if len(fc.commands) != 1 || fc.commands[0] != c.command {
				t.Fatalf("checker calls: %v, want %q after the resume", fc.commands, c.command)
			}
		})
	}
}
