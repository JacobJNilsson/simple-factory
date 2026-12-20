package engine_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// heldReview seeds a repo task with a push hold and runs its worker to a passed review.
func (v env) heldReview(t *testing.T) {
	t.Helper()
	tk := task.Task{ID: "t1", Title: "Title", Description: "Do it.", Goal: "Done.", Repo: "some/repo", Push: task.PushHold, State: task.Queued, Source: "lead"}
	if err := v.st.Create(tk); err != nil {
		t.Fatal(err)
	}
	v.tick(t)
	mustOK(t, v.run("worker-t1", "t1", "report done", "Committed."))
	mustOK(t, v.run("review-t1-1", "t1", "verdict pass", "Good."))
}

func TestAPassedReviewOfAHeldTaskAsksForNoPushAndTellsLead(t *testing.T) {
	v := newEnv(t)
	v.heldReview(t)

	if got := v.pushNotes(t); len(got) != 0 {
		t.Fatalf("the worker got a push request: %v", got)
	}
	if tk := v.state(t, "t1"); tk.State != task.Held || tk.Pushing {
		t.Fatalf("got %+v", tk)
	}
	got := v.inbox(t, "lead")
	if len(got) != 1 || got[0].From != "sfy" || !strings.Contains(got[0].Body, "waits for the operator") || !strings.Contains(got[0].Body, "sfy task push t1") {
		t.Fatalf("the lead got %v", got)
	}
}

func TestTheWorkerOfAHeldTaskLearnsThatTheOperatorHoldsThePush(t *testing.T) {
	v := newEnv(t)
	v.heldReview(t)

	if s := v.l.started[0]; !strings.Contains(s.Prompt, "holds the push") {
		t.Fatalf("started %+v", s)
	}
}

func TestTaskPushReleasesTheHoldAndStartsAWorkerThatMayPush(t *testing.T) {
	v := newEnv(t)
	v.heldReview(t)

	mustOK(t, v.run("lead", "", "task push", "", "t1"))

	if tk := v.state(t, "t1"); tk.State != task.Review || !tk.Pushing || !tk.Released {
		t.Fatalf("got %+v", tk)
	}
	last := v.l.started[len(v.l.started)-1]
	if last.Name != "worker-t1" || !strings.Contains(last.Prompt, pushNow) || strings.Contains(last.Prompt, "holds the push") {
		t.Fatalf("started %+v", last)
	}
	if last.PushBranch != "feat/t1-title" {
		t.Fatalf("PushBranch = %q, want feat/t1-title", last.PushBranch)
	}
	mustOK(t, v.run("worker-t1", "t1", "report pushed", "Pushed."))
	if tk := v.state(t, "t1"); tk.State != task.Approved {
		t.Fatalf("got %+v", tk)
	}
}

func TestThePushWorkerStartsWithTheSpecOfTheFirstWorker(t *testing.T) {
	v := newEnv(t)
	v.heldReview(t)
	first := v.l.started[0]

	mustOK(t, v.run("lead", "", "task push", "", "t1"))

	last := v.l.started[len(v.l.started)-1]
	first.Prompt, last.Prompt, last.PushBranch = "", "", ""
	if !reflect.DeepEqual(first, last) {
		t.Fatalf("first worker %+v, push worker %+v", first, last)
	}
}

func TestTaskPushNeedsAHeldTask(t *testing.T) {
	v := newEnv(t)
	v.seedRepo(t, task.Working, 1)

	mustFail(t, v.run("lead", "", "task push", "", "t1"), "needs held")
	mustFail(t, v.run("worker-t1", "t1", "task push", "", "t1"), "")
}

func TestFeedbackOnAHeldTaskKeepsTheHold(t *testing.T) {
	v := newEnv(t)
	v.heldReview(t)

	v.feedback(t, fix)

	if tk := v.state(t, "t1"); tk.State != task.Queued || tk.Push != task.PushHold || tk.Released || !tk.Reopened {
		t.Fatalf("got %+v", tk)
	}
	v.tick(t)
	if last := v.l.started[len(v.l.started)-1]; !strings.Contains(last.Prompt, "holds the push") {
		t.Fatalf("started %+v", last)
	}
}

func TestFeedbackAfterTheReleaseRestartsTheWorkerWithoutPush(t *testing.T) {
	v := newEnv(t)
	v.heldReview(t)
	mustOK(t, v.run("lead", "", "task push", "", "t1"))

	v.feedback(t, fix)

	if tk := v.state(t, "t1"); tk.State != task.Queued || tk.Released || tk.Pushing {
		t.Fatalf("got %+v", tk)
	}
	v.tick(t)
	if last := v.l.started[len(v.l.started)-1]; !strings.Contains(last.Prompt, "holds the push") || last.PushBranch != "" {
		t.Fatalf("started %+v, want a prompt that holds the push and an empty PushBranch", last)
	}
}

func TestATaskWithoutThePushSectionPushesAsBefore(t *testing.T) {
	v := newEnv(t)
	v.firstReview(t)
	mustOK(t, v.run("review-t1-1", "t1", "verdict pass", "Good."))

	if got := v.pushNotes(t); len(got) != 1 {
		t.Fatalf("worker got %v", v.workerBodies(t))
	}
	if strings.Contains(v.l.started[0].Prompt, "holds the push") {
		t.Fatalf("started %+v", v.l.started[0])
	}
}

func TestCancelEndsAHeldTask(t *testing.T) {
	v := newEnv(t)
	v.heldReview(t)

	mustOK(t, v.run("lead", "", "task cancel", "", "t1"))

	if got := v.state(t, "t1").State; got != task.Cancelled {
		t.Fatalf("got %s", got)
	}
}
