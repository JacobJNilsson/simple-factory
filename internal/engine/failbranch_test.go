package engine_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// A branch with round = true counts one round, and a fail at the round limit escalates.
// A fail branch with round = true starts the target's round session, because the new round's session never ran.
// An operator agent ends every session of the task, the round session of round 0 included.

// planningProcess starts a task at a planner with a round session, then runs the shell gate declare.
// A failed gate sends the task back to planning in a new round, so the tests can watch the round sessions.
const planningProcess = `
start = "planning"

[agents.planner]
harness = "claude"
prompt = "worker"
session = "round"
session_name = "plan"
ends = "done"

[agents.declare]
harness = "shell"
run = ["sh declare.sh"]

[lists.planning]
agents = ["planner", "declare"]

[lists.planning.then]
fail.declare = { list = "planning", round = true }
pass = "held"
`

// startPlanner queues task t1 under planningProcess with waking on, and ticks once so that plan-t1-0 starts.
func startPlanner(t *testing.T) (env, *fakeChecker) {
	t.Helper()
	v := newWakeEnv(t, wakeAll)
	fc := &fakeChecker{}
	v.e.SetChecker(fc)
	v.setProcess(t, planningProcess)
	if err := v.st.Create(task.Task{ID: "t1", Title: "Title", Description: "Do it.", Goal: "Done.", State: task.Queued, Source: "lead"}); err != nil {
		t.Fatal(err)
	}
	v.tick(t)
	return v, fc
}

// starts lists each started session as its name and whether it resumed.
func starts(v env) []string {
	var out []string
	for _, s := range v.l.started {
		if s.Resume {
			out = append(out, s.Name+" resumed")
			continue
		}
		out = append(out, s.Name)
	}
	return out
}

func TestAFailBranchWithARoundStartsTheNewRoundSession(t *testing.T) {
	v, fc := startPlanner(t)
	mustOK(t, v.run("plan-t1-0", "t1", "report done", "Plan."))

	fc.dones[0](engine.CheckResult{Err: errors.New("exit status 1"), Output: "gap\n"})
	v.tick(t)

	if tk := v.state(t, "t1"); tk.State != task.Feedback || tk.Round != 1 {
		t.Fatalf("got %s round %d, want feedback round 1", tk.State, tk.Round)
	}
	if got, want := starts(v), []string{"plan-t1-0", "plan-t1-1"}; !slices.Equal(got, want) {
		t.Fatalf("started %v, want %v", got, want)
	}
	if got := v.l.started[1].Prompt; !strings.Contains(got, "gap") {
		t.Errorf("plan-t1-1 starts with %q, want the failed gate's output", got)
	}
	if got := v.inbox(t, "plan-t1-1"); len(got) != 0 {
		t.Errorf("plan-t1-1 has %d messages, want the note in its prompt only", len(got))
	}
}

func TestATaskThatMovesOnEndsItsRoundZeroSession(t *testing.T) {
	v, fc := startPlanner(t)
	mustOK(t, v.run("plan-t1-0", "t1", "report done", "Plan."))

	fc.dones[0](engine.CheckResult{})

	if tk := v.state(t, "t1"); tk.State != task.Held || tk.Round != 0 {
		t.Fatalf("got %s round %d, want held round 0", tk.State, tk.Round)
	}
	if !slices.Contains(v.l.stopped, "plan-t1-0") {
		t.Errorf("stopped %v, want plan-t1-0", v.l.stopped)
	}
}

// retryProcess sends a failed gate into the list retry, which starts with the shell agent recheck, and counts a round on each fail.
// The tests count the rounds across fails into a list whose first agent saves no task.
const retryProcess = `
[agents.gate]
harness = "shell"
run = ["sh gate.sh"]

[agents.recheck]
harness = "shell"
run = ["sh recheck.sh"]

[lists.build]
agents = ["worker", "gate"]

[lists.build.then]
fail.gate = { list = "retry", round = true }
pass = "land"

[lists.retry]
agents = ["recheck"]

[lists.retry.then]
fail = { list = "retry", round = true }
pass = "land"
`

func TestAFailBranchIntoAShellListCountsARoundAndEscalatesAtTheLimit(t *testing.T) {
	v := newEnv(t)
	fc := v.seedChecked(t, task.Working, 0)
	v.setProcess(t, retryProcess)
	mustOK(t, v.run("worker-t1", "t1", "report done", "All done."))

	fc.dones[0](engine.CheckResult{Err: errors.New("exit status 1")})
	fc.dones[1](engine.CheckResult{Err: errors.New("exit status 1")})

	if tk := v.state(t, "t1"); tk.State != task.Working || tk.Round != 2 {
		t.Fatalf("after two fails: got %s round %d, want working round 2", tk.State, tk.Round)
	}

	fc.dones[2](engine.CheckResult{Err: errors.New("exit status 1")})

	if tk := v.state(t, "t1"); tk.State != task.Escalated || tk.Round != 3 {
		t.Fatalf("after three fails: got %s round %d, want escalated round 3", tk.State, tk.Round)
	}
	if want := []string{"sh gate.sh", "sh recheck.sh", "sh recheck.sh"}; !slices.Equal(fc.commands, want) {
		t.Errorf("shell runs %v, want %v", fc.commands, want)
	}
}

func TestAPassBranchWithARoundIntoAShellListCountsOneRound(t *testing.T) {
	v := newEnv(t)
	fc := v.seedChecked(t, task.Working, 0)
	v.setProcess(t, strings.Replace(retryProcess, `pass = "land"`, `pass = { list = "retry", round = true }`, 1))
	mustOK(t, v.run("worker-t1", "t1", "report done", "All done."))

	fc.dones[0](engine.CheckResult{})

	if tk := v.state(t, "t1"); tk.Round != 1 {
		t.Fatalf("round %d, want 1", tk.Round)
	}
	if want := []string{"sh gate.sh", "sh recheck.sh"}; !slices.Equal(fc.commands, want) {
		t.Errorf("shell runs %v, want %v", fc.commands, want)
	}
}
