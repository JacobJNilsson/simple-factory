package engine_test

import (
	"errors"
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
