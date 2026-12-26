package engine_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

const claimable = taskFile + "\n## Repo\n\n/srv/app\n"

// claimEnv returns an environment whose repos have an origin, with one queued task for each file.
func claimEnv(t *testing.T, files ...string) env {
	t.Helper()
	v := newEnv(t)
	v.ws.origin = "/srv/origin.git"
	for _, file := range files {
		mustOK(t, v.run("lead", "", "task new", file))
	}
	return v
}

// claim runs a claim command for t1 as the operator.
func (v env) claim(command, ref string) protocol.Answer {
	return v.run("", "", command, "", "t1", ref)
}

// change saves t1 after f changed it.
func (v env) change(t *testing.T, f func(*task.Task)) {
	t.Helper()
	tk := v.state(t, "t1")
	f(&tk)
	if err := v.st.Save(tk); err != nil {
		t.Fatal(err)
	}
}

func TestClaimTakeMovesAQueuedTaskToWorkingAndStartsNoSession(t *testing.T) {
	v := claimEnv(t, claimable)
	mustOK(t, v.run("lead", "", "task feedback", "Keep it small.", "t1"))

	a := v.claim("claim take", "r1")

	want := "{\n  \"branch\": \"feat/t1-title\",\n  \"existing\": false,\n  \"push_url\": \"/srv/origin.git\",\n" +
		"  \"feedback\": [\n    \"Keep it small.\"\n  ]\n}\n"
	if got := v.state(t, "t1"); a.Text != want || got.State != task.Working || got.Claim.Ref != "r1" || len(v.l.started) != 0 {
		t.Fatalf("answer %+v, t1 %+v, started %+v", a, got, v.l.started)
	}
	for _, c := range []struct{ got, want string }{
		{v.run("lead", "", "task show", "", "t1").Text, "Branch: feat/t1-title\nClaim: r1\n"},
		{v.run("lead", "", "task list", "").Text, "working (claimed)"},
		{v.listJSON().Text, `"claim": "r1"`},
	} {
		if !strings.Contains(c.got, c.want) {
			t.Errorf("%q lacks %q", c.got, c.want)
		}
	}
}

func TestAClaimedTaskHoldsNoSlotAndGetsNoAliveCheck(t *testing.T) {
	v := claimEnv(t, claimable, claimable)
	v.withMachine(1, 6, &fakeMachineSlots{})
	mustOK(t, v.claim("claim take", "r1"))
	v.l.dead = map[string]bool{"worker-t1": true}

	v.tickThrice(t)

	if got := v.state(t, "t1").Gone; got != "" || len(v.goneNotes(t)) != 0 || len(v.l.started) != 1 || v.l.started[0].Name != "worker-t2" {
		t.Fatalf("Gone %q, notes %q, started %+v", got, v.goneNotes(t), v.l.started)
	}
}

func TestClaimTakeRefuses(t *testing.T) {
	cases := []struct {
		name, file, mention string
		change              func(*task.Task)
	}{
		{"a new task", claimable, "needs queued", func(tk *task.Task) { tk.State = task.New }},
		{"a task that waits", claimable, "waits for t9", func(tk *task.Task) { tk.After = []string{"t9"} }},
		{"a reopened task", claimable, "reopened", func(tk *task.Task) { tk.Reopened, tk.State = true, task.Working }},
		{"a push hold", claimable + "\n## Push\n\nhold\n", "holds its push", nil},
		{"a list", claimable, "default process", func(tk *task.Task) { tk.List = "build" }},
		{"no repo", taskFile, "no ## Repo", nil},
		{"a workspace", claimable, "workspace", func(tk *task.Task) { tk.Dir = "/work/t1" }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := claimEnv(t, c.file)
			if c.change != nil {
				v.change(t, c.change)
			}

			mustFail(t, v.claim("claim take", "r1"), c.mention)

			if got := v.state(t, "t1").Claim; got != (task.Claim{}) {
				t.Fatalf("Claim = %+v", got)
			}
		})
	}
}

func TestClaimTakeRefusesABadRefAFailedGitStepAndARepoWithoutOrigin(t *testing.T) {
	v := claimEnv(t, claimable)
	mustFail(t, v.claim("claim take", "-r1"), "no claim ref")
	v.ws.createErr = errors.New("branch is busy")
	mustFail(t, v.claim("claim take", "r1"), "branch is busy")
	v.ws.createErr, v.ws.origin = nil, ""

	mustFail(t, v.claim("claim take", "r1"), "no push URL")

	// The task keeps the branch that the take created.
	if got := v.state(t, "t1"); got.State != task.Queued || got.Branch != "feat/t1-title" {
		t.Fatalf("t1 = %+v", got)
	}
}

func TestAReturnedTaskCanBeTakenAgainAndGoesToALocalWorkerWithItsFeedback(t *testing.T) {
	v := claimEnv(t, claimable)
	mustOK(t, v.run("lead", "", "task feedback", "Keep it small.", "t1"))
	mustOK(t, v.claim("claim take", "r1"))
	mustFail(t, v.claim("claim return", "r2"), `no claim "r2"`)
	mustOK(t, v.claim("claim return", "r1"))
	mustOK(t, v.claim("claim take", "r2"))
	mustOK(t, v.run("lead", "", "claim return", "", "t1", "r2"))

	v.tick(t)

	if got := v.state(t, "t1"); got.Claim != (task.Claim{}) || got.Reopened || len(v.l.started) != 1 || !strings.Contains(v.l.started[0].Prompt, "Keep it small.") {
		t.Fatalf("t1 %+v, started %+v", got, v.l.started)
	}
}

func TestOnlyReturnAndCancelChangeAClaimedTask(t *testing.T) {
	v := claimEnv(t, claimable)
	mustOK(t, v.claim("claim take", "r1"))
	mustFail(t, v.run("lead", "", "task edit", claimable, "t1"), "sfy claim return t1 r1")
	mustFail(t, v.run("lead", "", "escalate", "", "t1", "Stuck."), "sfy claim return t1 r1")
	v.change(t, func(tk *task.Task) { tk.Escalate("Stuck.") })
	mustFail(t, v.run("lead", "", "task resume", "", "t1"), "sfy claim return t1 r1")

	mustOK(t, v.claim("claim return", "r1"))
	mustOK(t, v.run("lead", "", "task resume", "", "t1"))
	mustOK(t, v.claim("claim take", "r2"))
	mustOK(t, v.run("lead", "", "task cancel", "", "t1"))

	if got := v.state(t, "t1"); got.State != task.Cancelled || got.Claim != (task.Claim{}) {
		t.Fatalf("t1 = %+v", got)
	}
}
