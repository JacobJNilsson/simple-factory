package engine_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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
		{name: "verdict pass with push", state: task.Review, round: 1, agent: "review-t1-1", command: "verdict pass", body: "Good.", start: "worker-t1", prompt: pushNow},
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
			if c.body == "Tests fail." && len(v.bodies(t, "worker-t1", c.body)) != 1 {
				t.Fatalf("worker inbox %+v, want the verdict once", v.inbox(t, "worker-t1"))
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
