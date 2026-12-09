package engine_test

// A check whose agent_prefix fails never ran, so it counts no round. sfy escalates the task at its worker, and a resume lets the worker run the check again.

import (
	"slices"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/session"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// fakeShellChecker records each StartShell spec and passes the call on to fakeChecker, so a test also gets the commands and the done calls.
type fakeShellChecker struct {
	fakeChecker
	specs []engine.ShellSpec
}

func (f *fakeShellChecker) StartShell(spec engine.ShellSpec, done func(engine.CheckResult)) {
	f.specs = append(f.specs, spec)
	f.Start(spec.Dir, spec.Command, done)
}

// prefixFailed is the result of a check whose agent_prefix did not run it.
var prefixFailed = engine.CheckResult{Err: &session.PreflightError{Cause: session.CausePrefixFailed, Msg: "agent_prefix cannot run a command (\"/no/prefix\")."}}

func TestACheckWhosePrefixFailsEscalatesTheTaskWithoutARound(t *testing.T) {
	v := newEnv(t)
	fc := v.seedChecked(t, task.Working, 0)
	mustOK(t, v.run("worker-t1", "t1", "report done", "All done."))

	fc.dones[0](prefixFailed)

	if tk := v.state(t, "t1"); tk.State != task.Escalated || tk.Before != task.Feedback || tk.Round != 0 {
		t.Fatalf("got %s before %s round %d, want escalated before feedback round 0", tk.State, tk.Before, tk.Round)
	}
	if len(v.reviewerPrompts()) != 0 {
		t.Error("a reviewer started after a check that could not start")
	}
}

func TestACheckWhosePrefixFailsTellsTheWorkerTheLeadAndTheOperator(t *testing.T) {
	v := newEnv(t)
	fc := v.seedChecked(t, task.Working, 0)
	mustOK(t, v.run("worker-t1", "t1", "report done", "All done."))

	fc.dones[0](prefixFailed)

	lead := v.inbox(t, "lead")
	if len(lead) != 1 || len(v.l.notified) != 1 {
		t.Fatalf("lead inbox %+v and notified %v, want one each", lead, v.l.notified)
	}
	for _, c := range []struct{ who, got, want string }{
		{"worker", workerBody(t, v), "agent_prefix cannot run a command (\"/no/prefix\").\n\nThe task is escalated. Run sfy report done again after the task resumes."},
		{"lead", lead[0].Body, "Its check cannot start. Fix this, then run sfy task resume t1: agent_prefix cannot run a command"},
		{"operator", v.l.notified[0], "Its check cannot start. Fix this, then run sfy task resume t1"},
	} {
		if !strings.Contains(c.got, c.want) {
			t.Errorf("%s got %q, want it to hold %q", c.who, c.got, c.want)
		}
	}
}

func TestAResumedTaskRunsItsCheckAgainAfterThePrefixFailed(t *testing.T) {
	v := newEnv(t)
	fc := v.seedChecked(t, task.Working, 0)
	mustOK(t, v.run("worker-t1", "t1", "report done", "All done."))
	fc.dones[0](prefixFailed)

	mustOK(t, v.run("", "", "task resume", "", "t1"))
	mustOK(t, v.run("worker-t1", "t1", "report done", "All done."))

	if !slices.Equal(fc.commands, []string{checkCommand, checkCommand}) {
		t.Fatalf("checker calls: %v, want the check twice", fc.commands)
	}
}

// mixedCheckProcess gives the check agent a command before the task's check.
const mixedCheckProcess = `
[agents.check]
run = ["echo gate", "{task_check}"]
`

func TestOnlyTheEntryWithTheTaskCheckRunsAsTheTaskCheck(t *testing.T) {
	v := newEnv(t)
	v.seedGate(t, mixedCheckProcess)
	sc := &fakeShellChecker{}
	v.e.SetChecker(sc)
	mustOK(t, v.run("worker-t1", "t1", "report done", "All done."))

	sc.dones[0](engine.CheckResult{})

	type marked struct {
		command   string
		taskCheck bool
	}
	var got []marked
	for _, s := range sc.specs {
		got = append(got, marked{s.Command, s.TaskCheck})
	}
	if want := []marked{{"echo gate", false}, {checkCommand, true}}; !slices.Equal(got, want) {
		t.Fatalf("specs = %+v, want %+v", got, want)
	}
}
