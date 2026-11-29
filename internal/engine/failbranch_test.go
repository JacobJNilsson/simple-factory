package engine_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// A fail branch with round = true starts the target's round session, because the new round's session never ran.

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
