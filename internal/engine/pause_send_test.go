package engine_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/pause"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

const goOn = "Go on, and report as usual."

// pausable makes the engine read the pause from the factory folder.
func (v env) pausable() {
	v.e.SetPause(func() (pause.Pause, bool) { return pause.ReadOwn(v.home) })
}

// setPause pauses or resumes the factory, as sfy pause and sfy resume do.
func (v env) setPause(t *testing.T, on bool) {
	t.Helper()
	err := pause.Remove(v.home)
	if on {
		_, err = pause.Write(v.home, pause.Pause{Since: v.clock.now, By: pause.Operator})
	}
	if err != nil {
		t.Fatal(err)
	}
}

// given returns the texts that sfy typed into the session or put in its note file.
func (v env) given(name string) []string {
	return slices.DeleteFunc(slices.Concat(v.l.sent, v.ch.delivered), func(s string) bool { return !strings.HasPrefix(s, name+": ") })
}

// bodies returns the unread messages of agent that contain part.
func (v env) bodies(t *testing.T, agent, part string) []string {
	t.Helper()
	var out []string
	for _, m := range v.inbox(t, agent) {
		if strings.Contains(m.Body, part) {
			out = append(out, m.Body)
		}
	}
	return out
}

func TestAPausedSessionGetsNoTextUntilTheResume(t *testing.T) {
	for _, c := range []struct {
		name, agent  string
		state        task.State
		round        int
		blocked, off bool
		goOns        int
	}{
		{name: "a working worker", agent: "worker-t1", state: task.Working, goOns: 1},
		{name: "a waiting reviewer", agent: "review-t1-1", state: task.Review, round: 1, goOns: 1},
		{name: "a blocked worker", agent: "worker-t1", state: task.Working, blocked: true},
		{name: "a blocked reviewer", agent: "review-t1-1", state: task.Review, round: 1, blocked: true},
		{name: "a gone worker", agent: "worker-t1", state: task.Working, off: true, goOns: 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := newEnv(t)
			v.pausable()
			v.seed(t, c.state, c.round)
			if c.blocked {
				mustOK(t, v.run(c.agent, "t1", "report blocked", "Which branch?"))
			}
			v.setPause(t, true)
			v.tick(t)
			if c.off {
				v.l.dead = map[string]bool{c.agent: true}
			}

			// Two turns end without a report, then a message arrives and every resend comes due.
			mustOK(t, v.run(c.agent, "t1", "hook turn-ended", ""))
			mustOK(t, v.run(c.agent, "t1", "hook turn-ended", ""))
			if !c.blocked && !c.off {
				mustOK(t, v.run("lead", "", "send", "", c.agent, "Use main."))
			}
			v.clock.now = v.clock.now.Add(20 * time.Minute)
			v.tick(t)
			v.tick(t)

			if got := v.given(c.agent); len(got) != 0 {
				t.Fatalf("the paused %s got %q", c.agent, got)
			}
			if !c.blocked { // A paused task shows no slot wait.
				v.statusShows(t, "t1", string(c.state))
			}
			if got := v.bodies(t, "lead", "Do not do the tasks yourself"); len(got) != 1 {
				t.Fatalf("pause notes %q, want one", got)
			}
			for _, part := range []string{"is gone", "has waited", "without a report"} {
				if got := v.bodies(t, "lead", part); len(got) != 0 {
					t.Fatalf("the lead got %q during the pause", got)
				}
			}

			v.setPause(t, false)
			v.tick(t)
			v.tick(t)

			// A gone session gets the text as the first message of its resume.
			got := v.bodies(t, c.agent, goOn)
			for _, s := range v.resumes() {
				if s.Name == c.agent {
					got = append(got, s.ResumePrompt)
				}
			}
			if len(got) != c.goOns {
				t.Fatalf("go on texts %q, want %d", got, c.goOns)
			}
			if got := v.bodies(t, "lead", "The pause of the factory has ended"); len(got) != 1 {
				t.Fatalf("resume notes %q, want one", got)
			}
			if c.blocked && c.state == task.Review { // A paused task still shows the block of its reviewer.
				v.setPause(t, true)
				v.tick(t)
				v.statusShows(t, "t1", "review (blocked since "+v.state(t, "t1").Blocked.Since.In(time.Local).Format("2006-01-02 15:04")+")")
				v.setPause(t, false)
			}
			switch {
			case c.blocked:
				if got := v.given(c.agent); len(got) != 0 || len(v.bodies(t, "lead", "has waited")) != 1 {
					t.Fatalf("the blocked %s got %q, lead inbox %+v", c.agent, got, v.inbox(t, "lead"))
				}
			case !c.off:
				if got := v.bodies(t, c.agent, "Use main."); len(got) != 1 || len(v.given(c.agent)) == 0 {
					t.Fatalf("after the resume %s has %q and got %q", c.agent, got, v.given(c.agent))
				}
			}
		})
	}
}

// The idle worker of a task in review waits for no one, so only its unread message brings it back.
func TestAMessageToAClosedIdleWorkerWakesItAfterTheResume(t *testing.T) {
	// A blocked reviewer gets no entry at the pause, so only the slot grant can bring the worker back.
	for name, c := range map[string]struct{ blocked, gone bool }{
		"a waiting reviewer": {}, "a blocked reviewer": {blocked: true}, "a gone blocked reviewer": {blocked: true, gone: true},
	} {
		t.Run(name, func(t *testing.T) { wakesTheIdleWorker(t, c.blocked, c.gone) })
	}
}

func wakesTheIdleWorker(t *testing.T, blocked, gone bool) {
	v := newWakeEnv(t, wakeAll)
	v.pausable()
	v.seed(t, task.Review, 1)
	if blocked {
		mustOK(t, v.run("review-t1-1", "t1", "report blocked", "Which branch?"))
	}
	v.l.dead = map[string]bool{"worker-t1": true, "review-t1-1": gone}
	v.tick(t) // It records a gone reviewer.
	v.setPause(t, true)
	mustOK(t, v.run("lead", "", "send", "", "worker-t1", "Keep the branch."))
	v.tick(t)
	if got := v.resumes(); len(got) != 0 {
		t.Fatalf("woke %+v during the pause", got)
	}

	v.setPause(t, false)
	v.tick(t) // The task gets its slot after the wakes of the tick.
	v.tick(t)

	if got := v.resumes(); len(got) != 1 || got[0].Name != "worker-t1" {
		t.Fatalf("resumes %+v, want the worker", got)
	}
}

// A restart of sfy keeps what it has to send at the resume, and writes the status of a resume that no process saw.
func TestANewEngineSendsTheResumeTextsAndRewritesTheStatus(t *testing.T) {
	v := newEnv(t)
	v.pausable()
	v.create(t, 1, 2, task.Working)
	v.create(t, 3, 1, task.Queued)
	v.setPause(t, true)
	v.tick(t)
	v.statusShows(t, "t3", "queued (paused)")
	v.setPause(t, false)

	v.clock.now = v.clock.now.Add(time.Second) // A message id holds the time.
	v.restart(v.st)
	v.pausable()
	v.tick(t)

	v.statusShows(t, "t3", "queued")
	if got := v.bodies(t, "worker-t1", goOn); len(got) != 1 {
		t.Fatalf("%d go on messages, want 1", len(got))
	}
}

func TestARestartLineThatAPauseHeldIsTypedAfterIt(t *testing.T) {
	v := newEnv(t)
	v.pausable()
	v.seed(t, task.Feedback, 1)
	v.setPause(t, true)
	v.clock.now = v.clock.now.Add(10 * time.Minute)
	v.tick(t)
	v.setPause(t, false)
	v.tick(t)

	if got := strings.Join(v.given("worker-t1"), "\n"); !strings.Contains(got, "sfy restarted.") {
		t.Fatalf("worker got %q, want the restart line", got)
	}
}

func TestAProgramCannotClaimATaskOfAPausedFactory(t *testing.T) {
	v := claimEnv(t, claimable)
	v.pausable()
	v.setPause(t, true)
	mustFail(t, v.claim("claim take", "r1"), "paused")
	v.setPause(t, false)
	mustOK(t, v.claim("claim take", "r1"))
}
