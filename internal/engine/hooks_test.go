package engine_test

// The tests in this file check that the busy, tool-done, took, turn-ended, idle and permission hooks answer without the engine's lock,
// and that the engine applies their reports in the order they arrived, before any later command.

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/session"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// holdHooks makes v's engine keep its reports waiting, until a command or a returned applier applies them.
func (v env) holdHooks() *[]func() {
	held := new([]func())
	engine.HoldHooks(v.e, held)
	return held
}

func TestAHookReportAnswersWhileAMultiplexerCallHoldsTheLock(t *testing.T) {
	typesIntoTurn := func(t *testing.T, v env) {
		a := v.run("", "", "lead type", "Web: now")

		mustOK(t, a)
		if !strings.HasPrefix(a.Text, "Typed the text into the running turn.") {
			t.Fatalf("lead type answered %q", a.Text)
		}
	}
	typesTheTakenText := func(t *testing.T, v env) {
		v.clock.now = v.clock.now.Add(time.Minute)

		v.tick(t)

		if !slices.Contains(v.l.sent, "lead: From operator:\nPlease rebase.") {
			t.Fatalf("typed %q", v.l.sent)
		}
	}
	remindsTheWorker := func(t *testing.T, v env) {
		if !slices.Contains(v.l.sent, "worker-t1: "+reminder) {
			t.Fatalf("typed %q", v.l.sent)
		}
	}
	holdsACommand := func(t *testing.T, v env) {
		mustOK(t, v.run("", "", "lead command", "", "/effort", "high"))
	}
	typesTheHeldCommand := func(t *testing.T, v env) {
		if !slices.Contains(v.l.sent, "lead: /effort high") {
			t.Fatalf("typed %q", v.l.sent)
		}
	}
	nothing := func(*testing.T, env) {}
	tests := []struct {
		agent, task, command, body string
		before, check              func(t *testing.T, v env)
		answer                     string
	}{
		{"lead", "", "hook busy", "", nothing, typesIntoTurn, ""},
		{"lead", "", "hook tool-done", "", nothing, typesIntoTurn, ""},
		{"lead", "", "hook took", "From operator:\nPlease rebase.", nothing, typesTheTakenText, ""},
		{"worker-t1", "t1", "hook turn-ended", "", nothing, remindsTheWorker, ""},
		{"lead", "", "hook idle", "", holdsACommand, typesTheHeldCommand, ""},
		{"worker-t1", "t1", "hook permission", "Bash: ls", nothing, nothing, "sfy denied this tool call."},
	}
	for _, tc := range tests {
		t.Run(tc.command, func(t *testing.T) {
			v := newEnv(t)
			v.queue(t, 1)
			tc.before(t, v)
			held := v.holdHooks()
			starting, release := make(chan struct{}), make(chan struct{})
			v.l.onStart = func(session.Spec) {
				close(starting)
				<-release
			}
			ticked := make(chan error, 1)
			go func() { ticked <- v.e.Tick() }()
			<-starting

			answered := make(chan protocol.Answer, 1)
			go func() { answered <- v.run(tc.agent, tc.task, tc.command, tc.body) }()

			select {
			case a := <-answered:
				mustOK(t, a)
				if !strings.HasPrefix(a.Text, tc.answer) {
					t.Errorf("answered %q, want %q", a.Text, tc.answer)
				}
			case <-time.After(time.Second):
				close(release)
				t.Fatal("no answer within a second")
			}
			close(release)
			if err := <-ticked; err != nil {
				t.Fatal(err)
			}
			for _, apply := range *held {
				apply()
			}
			tc.check(t, v)
		})
	}
}

func TestAFailedTurnEndAnswersOKAndLogs(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	v.l.sendErr = errors.New("no such pane")
	var log bytes.Buffer
	v.e.SetLog(&log)

	a := v.run("worker-t1", "t1", "hook turn-ended", "")

	mustOK(t, a)
	if !strings.Contains(log.String(), `hook "hook turn-ended" of worker-t1 failed`) {
		t.Fatalf("log:\n%s", &log)
	}
}

func TestACommandAppliesTheWaitingHookReportsFirst(t *testing.T) {
	v := newEnv(t)
	v.holdHooks()
	mustOK(t, v.run("lead", "", "hook busy", ""))

	a := v.run("", "", "lead type", "Web: now")

	mustOK(t, a)
	if !strings.HasPrefix(a.Text, "Typed the text into the running turn.") {
		t.Fatalf("lead type answered %q", a.Text)
	}
}

func TestReportsThatNoCommandFollowsApplyBetweenTickStepsAndInTheBackground(t *testing.T) {
	v := newEnv(t)
	v.queue(t, 1)
	mustOK(t, v.run("lead", "", "hook permission", "Bash: ls"))
	mustOK(t, v.run("", "", "lead type", "Web: tick"))
	held := v.holdHooks()
	v.l.onStart = func(session.Spec) { mustOK(t, v.run("lead", "", "hook tool-done", "")) }

	v.tick(t)
	afterTick := slices.Clone(v.l.sent)
	mustOK(t, v.run("lead", "", "hook permission", "Bash: ls"))
	mustOK(t, v.run("", "", "lead type", "Web: applier"))
	mustOK(t, v.run("lead", "", "hook tool-done", ""))
	(*held)[0]()

	if !slices.Contains(afterTick, "lead: Web: tick") || !slices.Contains(v.l.sent, "lead: Web: applier") {
		t.Fatalf("typed %q", v.l.sent)
	}
}

func TestHookReportsApplyInArrivalOrder(t *testing.T) {
	tests := []struct {
		name    string
		reports []string
		want    string
	}{
		{"the turn ended after it started", []string{"hook busy", "hook turn-ended"}, "Typed /effort high."},
		{"a turn started after the last one ended", []string{"hook turn-ended", "hook busy"}, "The lead does not wait for input now."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := newEnv(t)
			v.holdHooks()
			for _, report := range tc.reports {
				mustOK(t, v.run("lead", "", report, ""))
			}

			a := v.run("", "", "lead command", "", "/effort", "high")

			mustOK(t, a)
			if !strings.HasPrefix(a.Text, tc.want) {
				t.Fatalf("lead command answered %q, want %q", a.Text, tc.want)
			}
		})
	}
}

func TestAReportFromAnEarlierSessionIsDropped(t *testing.T) {
	const dropped = "dropped 1 hook reports of worker-t1 from before its start or stop"
	tests := []struct {
		name  string
		state task.State
		// arm makes a fake send the report at one point of the tick.
		arm         func(v env, report func())
		wantDropped int
	}{
		{"sent before the start", task.Queued, func(v env, report func()) { v.ws.beforePrepare = report }, 1},
		{"sent during the start", task.Queued, func(v env, report func()) {
			v.l.onStart = func(session.Spec) { report() }
		}, 0},
		{"sent while the session stops", task.Approved, func(v env, report func()) {
			v.l.onStop = func(name string) {
				if name == "worker-t1" {
					report()
				}
			}
		}, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := newEnv(t)
			v.seed(t, tc.state, 0)
			var log bytes.Buffer
			v.e.SetLog(&log)
			held := v.holdHooks()
			tc.arm(v, func() { mustOK(t, v.run("worker-t1", "t1", "hook busy", "")) })

			v.tick(t)
			for _, apply := range *held {
				apply()
			}

			if got := strings.Count(log.String(), dropped); got != tc.wantDropped || len(*held) != 1 {
				t.Fatalf("%d appliers held, %d drop lines, want %d:\n%s", len(*held), got, tc.wantDropped, &log)
			}
		})
	}
}

func TestHandOverTextsAppliesTheWaitingReportsFirst(t *testing.T) {
	v := newEnv(t)
	mustOK(t, v.run("lead", "", "hook permission", "Bash: ls"))
	mustOK(t, v.run("", "", "lead type", "Web: later"))
	v.holdHooks()
	mustOK(t, v.run("lead", "", "hook tool-done", ""))

	err := v.e.HandOverTexts()

	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"lead: Web: later"}; !slices.Equal(v.l.sent, want) {
		t.Fatalf("typed %q, want %q", v.l.sent, want)
	}
	if got := v.inbox(t, "lead"); len(got) != 0 {
		t.Fatalf("lead inbox: %+v", got)
	}
}
