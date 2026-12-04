package engine_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// A task that leaves its push step waits for no push, so its next round gets a review.
// Only the agent at the push step may report a push.

// sealProcess runs the shell agent seal after the push. A failed seal sends the task back to build, so the tests can watch the round after the push.
const sealProcess = `
[agents.seal]
harness = "shell"
run = ["sh seal.sh"]

[lists.ship]
agents = ["push", "seal", "land"]

[lists.ship.then]
fail.seal = "build"
`

// pushThenSeal runs a task with a repo under process through a passed review and a push, so that seal runs.
func pushThenSeal(t *testing.T, process string) (env, *fakeChecker) {
	t.Helper()
	v := newEnv(t)
	fc := &fakeChecker{}
	v.e.SetChecker(fc)
	v.setProcess(t, process)
	v.passedReview(t)
	mustOK(t, v.run("worker-t1", "t1", "report pushed", "Pushed."))
	return v, fc
}

func TestAFailAfterThePushStartsAReviewedRound(t *testing.T) {
	v, fc := pushThenSeal(t, sealProcess)

	fc.dones[0](engine.CheckResult{Err: errors.New("exit status 1")})

	if tk := v.state(t, "t1"); tk.State != task.Feedback || tk.Pushing {
		t.Fatalf("got %s with pushing %t, want feedback with no push", tk.State, tk.Pushing)
	}

	mustOK(t, v.run("worker-t1", "t1", "report done", "Fixed."))

	mustFail(t, v.run("worker-t1", "t1", "report pushed", "Pushed."), "waits for no push")
	mustOK(t, v.run("review-t1-2", "t1", "verdict pass", "Good."))
	if got := v.pushNotes(t); len(got) != 2 {
		t.Errorf("worker got %d push notes, want one for each passed review", len(got))
	}
}

// branchProcess runs the shell branch seal after the push. A seal that names no target sends the task back to build.
const branchProcess = `
[agents.seal]
harness = "shell"
run = ["sh seal.sh"]

[lists.ship]
agents = ["push"]

[lists.ship.then]
pass = { agent = "seal", to = ["land"] }
fail.seal = "build"
`

func TestEveryFailAfterThePushMessagesTheWorker(t *testing.T) {
	tests := []struct {
		name    string
		process string
		result  engine.CheckResult
		state   task.State
		// note is in the worker's message.
		note string
	}{
		{"a fail back to build", sealProcess, engine.CheckResult{Err: errors.New("exit status 1")}, task.Feedback, "exit status 1"},
		{"a fail at the last round", strings.Replace(sealProcess, `agents = ["push", "seal", "land"]`, "agents = [\"push\", \"seal\", \"land\"]\nmax_rounds = 1", 1), engine.CheckResult{Err: errors.New("exit status 1")}, task.Escalated, "exit status 1"},
		{"a fail to escalated", strings.Replace(sealProcess, `fail.seal = "build"`, `fail.seal = "escalated"`, 1), engine.CheckResult{Err: errors.New("exit status 1")}, task.Escalated, "exit status 1"},
		{"a check that cannot start", sealProcess, prefixFailed, task.Escalated, "cannot start"},
		{"a branch that names no target", branchProcess, engine.CheckResult{Output: "nowhere\n"}, task.Feedback, "named none of"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, fc := pushThenSeal(t, tt.process)

			fc.dones[0](tt.result)

			if tk := v.state(t, "t1"); tk.State != tt.state {
				t.Fatalf("task is %s, want %s", tk.State, tt.state)
			}
			// The pass resumed the worker once, and the fail note arrives as a message in the same session.
			if r := v.resumes(); len(r) != 1 {
				t.Errorf("resumes %+v, want only the one at the pass", r)
			}
			if got := v.workerBodies(t); !slices.ContainsFunc(got, func(b string) bool { return strings.Contains(b, tt.note) }) {
				t.Errorf("worker-t1 got %q, want a message that holds %q", got, tt.note)
			}
		})
	}
}

func TestAPushReportWhileTheStepAfterThePushRunsIsRefused(t *testing.T) {
	v, _ := pushThenSeal(t, sealProcess)

	mustFail(t, v.run("worker-t1", "t1", "report pushed", "Pushed again."), "sfy runs the seal now")
}

func TestAFailAfterThePushThatEscalatesResumesWithNoPush(t *testing.T) {
	v, fc := pushThenSeal(t, strings.Replace(sealProcess, `fail.seal = "build"`, `fail.seal = "escalated"`, 1))

	fc.dones[0](engine.CheckResult{Err: errors.New("exit status 1")})

	if tk := v.state(t, "t1"); tk.State != task.Escalated || tk.Pushing {
		t.Fatalf("got %s with pushing %t, want escalated with no push", tk.State, tk.Pushing)
	}

	mustOK(t, v.run("", "", "task resume", "", "t1"))

	if tk := v.state(t, "t1"); tk.State != task.Feedback || tk.Pushing {
		t.Fatalf("after the resume: got %s with pushing %t, want feedback with no push", tk.State, tk.Pushing)
	}
	mustOK(t, v.run("worker-t1", "t1", "report done", "Fixed."))
	mustOK(t, v.run("review-t1-2", "t1", "verdict pass", "Good."))
}
