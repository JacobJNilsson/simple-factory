package engine_test

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/envrun"
	"github.com/JacobJNilsson/simple-factory/internal/session"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// goneNotes returns the bodies of the lead's messages that say a session is gone.
func (v env) goneNotes(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, m := range v.inbox(t, "lead") {
		if strings.Contains(m.Body, "is gone") {
			out = append(out, m.Body)
		}
	}
	return out
}

// tickThrice ticks as often as an alive check may fail before sfy tells the lead.
func (v env) tickThrice(t *testing.T) {
	t.Helper()
	for range 3 {
		v.tick(t)
	}
}

func TestTheLeadHearsOnceThatAWorkerIsGone(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 1)
	v.l.dead = map[string]bool{"worker-t1": true}

	v.tickThrice(t)

	want := "The worker of task t1 is gone. Its session no longer runs."
	if got := v.goneNotes(t); len(got) != 1 || got[0] != want {
		t.Fatalf("the lead got %q", got)
	}
}

func (f *fakeLauncher) StartError(string) string { return envrun.StartError(f.sessionDir) }

func TestTheGoneNoteHoldsTheErrorOfAProgramThatCouldNotRun(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 1)
	dir, program := t.TempDir(), filepath.Join(t.TempDir(), "no-agent")
	argv, err := envrun.Wrap(dir, nil, true, true, "sfy", []string{program})
	if err != nil {
		t.Fatal(err)
	}
	// The exec fails, so Run returns and this process goes on.
	if err := envrun.Run(argv[2:]); err == nil {
		t.Fatal("run succeeded")
	}
	v.l.sessionDir, v.l.dead = dir, map[string]bool{"worker-t1": true}

	v.tickThrice(t)

	want := "The worker of task t1 is gone. Its session no longer runs. It could not start: run: " + program + ": no such file or directory."
	if got := v.goneNotes(t); len(got) != 1 || got[0] != want {
		t.Fatalf("the lead got %q", got)
	}
}

func TestTheLeadHearsOnceThatAReviewerIsGone(t *testing.T) {
	v := newEnv(t)
	v.firstReview(t)
	v.l.dead = map[string]bool{"review-t1-1": true}

	v.tickThrice(t)

	want := "The reviewer of task t1 is gone. Its session no longer runs."
	if got := v.goneNotes(t); len(got) != 1 || got[0] != want {
		t.Fatalf("the lead got %q", got)
	}
	if got := v.state(t, "t1").State; got != task.Review {
		t.Fatalf("got %s", got)
	}
}

func TestAReviewerThatRunsAgainIsToldAgainWhenItIsGone(t *testing.T) {
	v := newEnv(t)
	v.firstReview(t)
	v.l.dead = map[string]bool{"review-t1-1": true}
	v.tickThrice(t)

	v.l.dead = nil
	v.after(t, 20*time.Second)
	v.l.dead = map[string]bool{"review-t1-1": true}
	v.after(t, 20*time.Second)

	if got := v.goneNotes(t); len(got) != 2 {
		t.Fatalf("the lead got %q", got)
	}
}

func TestATaskThatWaitsForAPushReportsNoGoneReviewer(t *testing.T) {
	v := newEnv(t)
	v.firstReview(t)
	mustOK(t, v.run("review-t1-1", "t1", "verdict pass", "Looks right."))
	if !slices.Contains(v.l.stopped, "review-t1-1") {
		t.Fatalf("the reviewer kept running: %v", v.l.stopped)
	}
	if tk := v.state(t, "t1"); tk.State != task.Review || !tk.Pushing {
		t.Fatalf("got %+v", tk)
	}
	v.l.dead = map[string]bool{"review-t1-1": true}

	v.tickThrice(t)

	if got := v.goneNotes(t); len(got) != 0 {
		t.Fatalf("the lead got %q", got)
	}
}

func TestAGoneWorkerFreesItsSlot(t *testing.T) {
	v := newEnv(t)
	v.oneSlot(0)
	v.create(t, 1, 1, task.Working)
	v.create(t, 2, 1, task.Queued)
	v.l.dead = map[string]bool{"worker-t1": true}

	v.tick(t)
	v.tick(t)

	if got := v.state(t, "t1").Gone; got != "worker-t1" {
		t.Errorf("t1 has Gone %q, want worker-t1", got)
	}
	if got := v.state(t, "t2").State; got != task.Working {
		t.Errorf("t2 is %s, want working", got)
	}
}

func TestAGoneWorkerThatRunsAgainClearsGone(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 1)
	v.l.dead = map[string]bool{"worker-t1": true}
	v.tick(t)

	v.l.dead = nil
	v.after(t, 20*time.Second)

	if got := v.state(t, "t1").Gone; got != "" {
		t.Errorf("t1 has Gone %q, want none", got)
	}
}

func TestAWorkerThatEndsIsFoundGone20SecondsAfterItsLastCheck(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 1)
	v.tick(t)
	v.l.dead = map[string]bool{"worker-t1": true}

	v.after(t, 18*time.Second)

	if got := v.goneNotes(t); len(got) != 0 {
		t.Fatalf("after 18 seconds the lead got %q", got)
	}

	v.after(t, 2*time.Second)

	if got := v.goneNotes(t); len(got) != 1 {
		t.Fatalf("after 20 seconds the lead got %q", got)
	}
}

// The wake cap stops the wake, so only the answer of the check before the wake can tell the lead.
func TestAWorkerThatAWakeCheckFindsGoneIsToldInTheSameTick(t *testing.T) {
	v := newWakeEnv(t, config.Wake{Worker: true, MaxPerHour: 1})
	v.startedWorker(t)
	v.l.onStart = func(session.Spec) { v.l.dead = nil }
	mustOK(t, v.run("lead", "", "send", "", "worker-t1", "first"))
	v.tick(t)
	v.l.dead = map[string]bool{"worker-t1": true}
	mustOK(t, v.run("lead", "", "send", "", "worker-t1", "second"))

	v.after(t, 10*time.Second)

	if got := v.resumes(); len(got) != 1 {
		t.Fatalf("resumes %+v", got)
	}
	if got := v.goneNotes(t); len(got) != 1 {
		t.Fatalf("the lead got %q", got)
	}
}

// The send command checks the worker of a kind that does not wake, between two ticks.
func TestAFailedCheckIsRepeatedAtTheNextTick(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 1)
	v.tick(t)
	v.l.aliveErrOf = map[string]error{"worker-t1": errors.New("no answer")}
	mustOK(t, v.run("lead", "", "send", "", "worker-t1", "hello"))
	v.l.aliveErrOf, v.l.dead = nil, map[string]bool{"worker-t1": true}

	v.after(t, 2*time.Second)

	if got := v.goneNotes(t); len(got) != 1 {
		t.Fatalf("the lead got %q", got)
	}
}

// The successful check of the send command ends the run of failures, so the third failure is not the third in a row.
func TestAnAnswerBetweenTicksResetsTheCountOfFailedChecks(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 1)
	failing := map[string]error{"worker-t1": errors.New("no answer")}
	v.l.aliveErrOf = failing
	v.tick(t)
	v.tick(t)
	v.l.aliveErrOf = nil
	mustOK(t, v.run("lead", "", "send", "", "worker-t1", "hello"))
	v.l.aliveErrOf = failing

	v.after(t, 20*time.Second)

	if got := v.leadNotes(t, "cannot tell"); len(got) != 0 {
		t.Fatalf("the lead got %q", got)
	}
}

// A task in review waits for its reviewer, so only a gone reviewer frees the slot for the queued t2.
func TestInReviewOnlyAGoneReviewerFreesTheSlot(t *testing.T) {
	for _, tc := range []struct {
		dead, wantGone string
		wantT2         task.State
	}{
		{dead: "review-t1-1", wantGone: "review-t1-1", wantT2: task.Working},
		{dead: "worker-t1", wantGone: "", wantT2: task.Queued},
	} {
		t.Run(tc.dead, func(t *testing.T) {
			v := newEnv(t)
			v.oneSlot(0)
			v.firstReview(t)
			v.create(t, 2, 1, task.Queued)
			v.l.dead = map[string]bool{tc.dead: true}

			v.tick(t)
			v.tick(t)

			if got := v.state(t, "t1").Gone; got != tc.wantGone {
				t.Errorf("t1 has Gone %q, want %q", got, tc.wantGone)
			}
			if got := v.state(t, "t2").State; got != tc.wantT2 {
				t.Errorf("t2 is %s, want %s", got, tc.wantT2)
			}
		})
	}
}

func TestTheLeadHearsThatSfyCannotTellWhetherAReviewerRuns(t *testing.T) {
	v := newEnv(t)
	v.firstReview(t)
	v.l.aliveErrOf = map[string]error{"review-t1-1": errors.New("no answer")}

	v.tickThrice(t)

	var got []string
	for _, m := range v.inbox(t, "lead") {
		if strings.Contains(m.Body, "cannot tell") {
			got = append(got, m.Body)
		}
	}
	if len(got) != 1 || got[0] != "sfy cannot tell whether review-t1-1 runs: no answer" {
		t.Fatalf("the lead got %q", got)
	}
}
