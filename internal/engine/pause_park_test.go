package engine_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

func TestAPauseParksSessionStartsUntilTheResume(t *testing.T) {
	// dead is gone for the whole run, and start is the one session that starts after the resume, with prompt in its first message.
	for _, c := range []struct {
		name                       string
		state                      task.State
		round                      int
		dead, agent, command, body string
		start, prompt              string
	}{
		{name: "report done", state: task.Working, agent: "worker-t1", command: "report done", start: "review-t1-1", prompt: "Review this task."},
		{name: "verdict pass with push", state: task.Review, round: 1, agent: "review-t1-1", command: "verdict pass", body: "Good.", start: "worker-t1", prompt: "Review round 1 of task t1 passed."},
		{name: "verdict fail of a counted round", state: task.Review, round: 1, agent: "review-t1-1", command: "verdict fail", body: "Tests fail."},
		{name: "task resume with a gone worker", state: task.Escalated, dead: "worker-t1", agent: "lead", command: "task resume", start: "worker-t1", prompt: goOn},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := newEnv(t)
			v.pausable()
			v.seedRepo(t, c.state, c.round)
			tk := v.state(t, "t1")
			tk.Before = task.Working // Only task resume reads it.
			mustSave(t, v, tk)
			v.setPause(t, true)
			v.tick(t)
			v.l.dead = map[string]bool{c.dead: true}

			mustOK(t, v.run(c.agent, "t1", c.command, c.body, "t1"))
			if err := v.e.RenewPushNotes(); err != nil { // A restart of sfy at a push step parks the push note too.
				t.Fatal(err)
			}
			v.tick(t)

			if len(v.l.started) != 0 || slices.Contains(v.l.stopped, "worker-t1") {
				t.Fatalf("during the pause: started %+v, stopped %v", v.l.started, v.l.stopped)
			}
			if v.state(t, "t1").HoldsSlot() {
				t.Fatal("the paused task holds a slot")
			}

			v.setPause(t, false)
			v.clock.now = v.clock.now.Add(time.Second) // A new engine takes over, and a message id holds the time.
			v.restart(v.st)
			v.pausable()
			v.tick(t)
			v.tick(t)

			var names, prompts string
			for _, s := range v.l.started {
				names, prompts = names+s.Name, prompts+s.Prompt
			}
			if names != c.start || !strings.Contains(prompts, c.prompt) {
				t.Fatalf("started %q with %q, want %q with %q", names, prompts, c.start, c.prompt)
			}
			// The task waited for no worker at the pause, so the verdict is all that the worker gets.
			if c.body == "Tests fail." && (len(v.bodies(t, "worker-t1", c.body)) != 1 || len(v.bodies(t, "worker-t1", goOn)) != 0) {
				t.Fatalf("worker inbox %+v, want only the verdict", v.inbox(t, "worker-t1"))
			}
			if entries, err := v.st.Parked("t1"); err != nil || len(entries) != 0 {
				t.Fatalf("entries stay: %+v, %v", entries, err)
			}
		})
	}
}

func TestARepeatAfterAStoreErrorSendsOnlyWhatIsMissing(t *testing.T) {
	v := newEnv(t)
	v.pausable()
	v.create(t, 1, 2, task.Working)
	v.setPause(t, true)
	v.tick(t)
	v.setPause(t, false)
	// A file in place of the inbox folder fails each message to worker-t2.
	inbox := filepath.Join(v.home, "inbox", "worker-t2")
	if err := errors.Join(os.MkdirAll(filepath.Dir(inbox), 0o700), os.WriteFile(inbox, nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	if err := v.e.Tick(); err == nil {
		t.Fatal("the store error did not show")
	}
	if err := os.Remove(inbox); err != nil {
		t.Fatal(err)
	}
	v.tick(t)

	for _, name := range []string{"worker-t1", "worker-t2"} {
		if got := v.bodies(t, name, goOn); len(got) != 1 {
			t.Fatalf("%s got %d go on messages, want one", name, len(got))
		}
	}
	if got := v.bodies(t, "lead", "The pause of the factory has ended"); len(got) != 1 {
		t.Fatalf("resume notes %q, want one", got)
	}
}

// renew does what a new sfy process does before its first tick.
func renew(t *testing.T, v env) {
	t.Helper()
	if err := v.e.RenewPushNotes(); err != nil {
		t.Fatal(err)
	}
}

func TestAParkedPushNoteRunsOnceAndOnlyWhileThePushWaits(t *testing.T) {
	for _, c := range []struct {
		name          string
		before, after func(t *testing.T, v env)
		starts        int
	}{
		{name: "sfy starts after sfy resume", after: renew, starts: 1},
		{name: "task resume after sfy resume", after: taskResumed, starts: 1,
			before: func(t *testing.T, v env) { mustOK(t, v.run("lead", "", "escalate", "", "t1", "wait")) }},
		{name: "feedback ends the push wait", before: func(t *testing.T, v env) { v.feedback(t, fix) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := newEnv(t)
			v.pausable()
			v.seedRepo(t, task.Review, 1)
			v.setPause(t, true)
			verdictPassed(t, v)
			if c.before != nil {
				c.before(t, v)
			}
			v.setPause(t, false)
			if c.after != nil {
				c.after(t, v)
			}
			v.tick(t)
			v.tick(t)

			passed := 0
			for _, s := range v.l.started {
				if strings.Contains(s.Prompt, "Review round 1 of task t1 passed.") {
					passed++
				}
			}
			if passed != c.starts || len(v.l.started) != c.starts {
				t.Fatalf("started %+v, want %d with the pass note", v.l.started, c.starts)
			}
		})
	}
}

func verdictPassed(t *testing.T, v env) {
	t.Helper()
	mustOK(t, v.run("review-t1-1", "t1", "verdict pass", "Good."))
}

func taskResumed(t *testing.T, v env) {
	t.Helper()
	mustOK(t, v.run("lead", "", "task resume", "", "t1"))
}

func TestADirectStartRemovesTheParkedEntry(t *testing.T) {
	v := newEnv(t)
	v.pausable()
	v.seedRepo(t, task.Review, 1)
	verdictPassed(t, v)
	v.setPause(t, true)
	v.tick(t)
	v.setPause(t, false)

	renew(t, v)
	v.tick(t)

	if got := v.bodies(t, "worker-t1", goOn); len(got) != 0 {
		t.Fatalf("the started worker also got %q", got)
	}
}

func TestAFailedResumeIsNotTriedAgain(t *testing.T) {
	v := newWakeEnv(t, wakeAll)
	v.pausable()
	v.create(t, 1, 2, task.Working)
	v.setPause(t, true)
	v.tick(t)
	v.setPause(t, false)
	v.l.dead, v.l.startErr = map[string]bool{"worker-t1": true}, errors.New("no conversation")
	// The store error for worker-t2 keeps the resume step unfinished.
	inbox := filepath.Join(v.home, "inbox", "worker-t2")
	if err := errors.Join(os.MkdirAll(filepath.Dir(inbox), 0o700), os.WriteFile(inbox, nil, 0o600)); err != nil {
		t.Fatal(err)
	}

	for range 3 {
		if err := v.e.Tick(); err == nil {
			t.Fatal("the store error did not show")
		}
	}

	if got := v.bodies(t, "worker-t1", goOn); len(got) != 1 {
		t.Fatalf("%d go on messages, want one", len(got))
	}
	if got := v.bodies(t, "lead", "could not wake worker-t1"); len(got) != 1 {
		t.Fatalf("lead notes %q, want one", got)
	}
}

func TestTaskResumeRunsAParkedStartThatFailed(t *testing.T) {
	for who, c := range map[string]struct {
		name  string
		state task.State
		round int
	}{"worker": {"worker-t1", task.Working, 0}, "reviewer": {"review-t1-1", task.Review, 1}} {
		t.Run(who, func(t *testing.T) {
			v := newEnv(t) // wake is off.
			v.seed(t, c.state, c.round)
			if err := v.st.Park("t1", c.name, store.ParkEntry{Agent: who, Prompt: "Do this task."}); err != nil {
				t.Fatal(err)
			}
			v.l.dead, v.l.startErr = map[string]bool{c.name: true}, errors.New("no pane")
			for range 3 {
				_ = v.e.Tick() // Each start fails.
			}
			if got := v.bodies(t, "lead", "Its "+who+" failed to start"); len(got) != 1 {
				t.Fatalf("lead inbox %+v", v.inbox(t, "lead"))
			}
			v.l.startErr = nil

			mustOK(t, v.run("lead", "", "task resume", "", "t1"))
			v.tick(t)

			if len(v.l.started) == 0 || v.l.started[len(v.l.started)-1].Name != c.name {
				t.Fatalf("started %+v, want %s", v.l.started, c.name)
			}
		})
	}
}
