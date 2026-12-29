package engine_test

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/drop"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/store"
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

// claimedIn returns an environment whose t1 is claimed and is in state at round, with the push wait when pushing.
func claimedIn(t *testing.T, state task.State, round int, pushing bool) env {
	t.Helper()
	v := claimEnv(t, claimable)
	mustOK(t, v.claim("claim take", "r1"))
	v.change(t, func(tk *task.Task) {
		tk.State, tk.Round, tk.Pushing = state, round, pushing
		tk.MoveTo(tk.StatePosition())
	})
	return v
}

// event sends one event of the claim r1 of t1.
func (v env) event(seq, name, text string) protocol.Answer {
	return v.run("", "", "claim report", text, append([]string{"t1", "r1", seq}, strings.Fields(name)...)...)
}

// outcome describes what an event may change.
func (v env) outcome(t *testing.T) string {
	t.Helper()
	tk := v.state(t, "t1")
	var notes []string
	for _, m := range v.inbox(t, "lead") {
		notes = append(notes, m.From+": "+m.Body)
	}
	return fmt.Sprintf("%s round %d pushing %t block %q %q note %q seq %d notes %q",
		tk.State, tk.Round, tk.Pushing, tk.Blocked.Agent, tk.Blocked.Text, tk.Note, tk.Claim.Seq, notes)
}

func TestEachEventOfAClaimedTaskChangesTheTask(t *testing.T) {
	cases := []struct {
		event   string
		state   task.State
		pushing bool
		want    string
	}{
		{"verdict fail", task.Review, false, `feedback round 1 pushing false block "" "" note "" seq 1 notes []`},
		{"progress", task.Working, false, `working round 1 pushing false block "" "" note "Text" seq 1 notes []`},
		{"done", task.Feedback, false, `review round 2 pushing false block "" "" note "Text" seq 1 notes []`},
		{"blocked worker", task.Working, false, `working round 1 pushing false block "worker-t1" "Text" note "" seq 1 notes ["worker-t1: Task t1 is blocked: Text"]`},
		{"blocked worker", task.Review, true, `review round 1 pushing true block "worker-t1" "Text" note "" seq 1 notes ["worker-t1: Task t1 is blocked: Text"]`},
		{"blocked reviewer", task.Review, false, `review round 1 pushing false block "review-t1-1" "Text" note "" seq 1 notes ["review-t1-1: Task t1 is blocked: Text"]`},
		{"check-failed", task.Review, false, `feedback round 1 pushing false block "" "" note "" seq 1 notes []`},
		{"verdict pass", task.Review, false, `review round 1 pushing true block "" "" note "" seq 1 notes []`},
		{"escalated", task.Working, false, `escalated round 1 pushing false block "" "" note "" seq 1 notes ["sfy: Task t1 is escalated. Text"]`},
	}
	for _, c := range cases {
		t.Run(c.event+" in "+string(c.state), func(t *testing.T) {
			v := claimedIn(t, c.state, 1, c.pushing)

			mustOK(t, v.event("1", c.event, "Text\n"))

			if got := v.outcome(t); got != c.want || len(v.l.started) != 0 {
				t.Fatalf("got  %s\nwant %s\nstarted %+v", got, c.want, v.l.started)
			}
		})
	}
}

func TestARepeatedEventChangesNothingAndARefusedOneFails(t *testing.T) {
	v := claimedIn(t, task.Working, 0, false)
	mustOK(t, v.event("2", "done", "Done."))
	want := v.outcome(t)

	mustOK(t, v.event("2", "done", "Again."))
	mustOK(t, v.event("1", "verdict fail", "Late."))
	for _, c := range []struct{ seq, event, mention string }{
		{"3", "done", "needs working or feedback"},
		{"3", "blocked worker", "needs working or feedback"},
		{"3", "pushed " + pushedSHA, "waits for its push"},
		{"3", "merged", "no event"},
		{"3", "progress now", "no event"},
		{"0", "escalated", "no event number"},
	} {
		if a := v.event(c.seq, c.event, "Text"); a.Retry {
			t.Errorf("%s: %+v asks for a resend", c.event, a)
		} else {
			mustFail(t, a, c.mention)
		}
	}
	mustFail(t, v.run("", "", "claim report", "", "t1", "r2", "3", "escalated"), `no claim "r2"`)
	mustFail(t, v.run("", "", "claim report", "", "t9", "r1", "3", "escalated"), "no task")
	mustFail(t, v.event("3", "escalated", strings.Repeat("x", 1<<20+1)), "at most")

	if got := v.outcome(t); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestAtTheLastRoundAHeldPushRefusesAPassAndAFailKeepsFeedback(t *testing.T) {
	v := claimedIn(t, task.Review, 3, false)
	v.change(t, func(tk *task.Task) { tk.Push = task.PushHold })
	mustFail(t, v.event("1", "verdict pass", "Good."), "holds its push")

	mustOK(t, v.event("1", "verdict fail", "Wrong."))

	if got := v.state(t, "t1"); got.State != task.Feedback || got.Round != 3 {
		t.Fatalf("t1 = %+v", got)
	}
}

func TestADoneAfterAFailedCheckCountsANewRound(t *testing.T) {
	v := claimedIn(t, task.Working, 0, false)
	var got []string

	for i, event := range []string{"done", "check-failed", "done"} {
		mustOK(t, v.event(strconv.Itoa(i+1), event, "Text"))
		tk := v.state(t, "t1")
		got = append(got, fmt.Sprintf("%s %d", tk.State, tk.Round))
	}

	if want := []string{"review 1", "feedback 1", "review 2"}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// withDrops gives the engine a drop folder, where it writes the replies on claimed tasks.
func (v env) withDrops(t *testing.T) {
	t.Helper()
	f := drop.Folder{Home: v.home}
	if err := f.Prepare(); err != nil {
		t.Fatal(err)
	}
	v.e.SetDrops(f)
}

// claimReplies returns the replies on claimed tasks, each without its Id line.
func (v env) claimReplies(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, r := range v.replies(t, "claim") {
		head, rest, _ := strings.Cut(r, "Id: ")
		_, rest, _ = strings.Cut(rest, "\n")
		out = append(out, head+rest)
	}
	return out
}

func TestASendToAClaimedTaskWritesAReplyAndClearsTheBlock(t *testing.T) {
	// wake.worker is off here, so only a session of a claimed task may be gone and still take a message.
	for name, gone := range map[string]bool{"a session that answers": false, "a session recorded as gone": true} {
		t.Run(name, func(t *testing.T) {
			v := claimedIn(t, task.Working, 0, false)
			v.withDrops(t)
			mustOK(t, v.event("1", "blocked worker", "Which branch?"))
			v.l.dead = map[string]bool{"worker-t1": gone}

			mustOK(t, v.run("lead", "", "send", "", "worker-t1", "Use main."))

			want := []string{"To: drop:claim\nFrom: lead\nKind: message\nRe: r1\nTask: t1\nAgent: worker-t1\n\nUse main.\n"}
			if got := v.claimReplies(t); !slices.Equal(got, want) {
				t.Errorf("replies %q, want %q", got, want)
			}
			if got := v.state(t, "t1").Blocked; got != (task.Block{}) || len(v.inbox(t, "worker-t1")) != 0 {
				t.Errorf("Blocked %+v, inbox %+v", got, v.inbox(t, "worker-t1"))
			}
		})
	}
}

func TestFeedbackOnAClaimedTaskWritesAReplyAndKeepsItPending(t *testing.T) {
	cases := []struct {
		state, want task.State
		pushing     bool
	}{
		{task.Working, task.Working, false},
		{task.Review, task.Feedback, false},
		{task.Review, task.Feedback, true},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%s pushing %t", c.state, c.pushing), func(t *testing.T) {
			v := claimedIn(t, c.state, 1, c.pushing)
			v.withDrops(t)

			mustOK(t, v.run("", "", "task feedback", "Keep it small.", "t1"))

			want := []string{"To: drop:claim\nFrom: operator\nKind: feedback\nRe: r1\nTask: t1\n\nKeep it small.\n"}
			if got := v.claimReplies(t); !slices.Equal(got, want) {
				t.Errorf("replies %q, want %q", got, want)
			}
			got := v.state(t, "t1")
			if got.State != c.want || got.Pushing || !slices.Equal(got.Pending, []string{"Keep it small."}) || len(v.inbox(t, "worker-t1")) != 0 {
				t.Errorf("t1 = %+v", got)
			}
		})
	}
}

func TestFeedbackBringsAnEscalatedClaimedTaskBackToApproval(t *testing.T) {
	// A push wait at the escalation is the case that leaves the most state behind.
	for _, passed := range []bool{false, true} {
		t.Run(fmt.Sprintf("escalated after a pass %t", passed), func(t *testing.T) {
			v := claimEnv(t, claimable)
			v.withDrops(t)
			v.ws.confirmSHA = pushedSHA
			mustOK(t, v.claim("claim take", "r1"))
			mustOK(t, v.event("1", "done", "Done."))
			if passed {
				mustOK(t, v.event("2", "verdict pass", "Good."))
			}
			mustOK(t, v.event("3", "escalated", "Stuck."))
			mustFail(t, v.run("lead", "", "task resume", "", "t1"), "sfy task feedback t1")

			mustOK(t, v.run("lead", "", "task feedback", "Use main.", "t1"))

			got := v.state(t, "t1")
			if got.State != task.Feedback || got.Round != 1 || got.Claim != (task.Claim{Ref: "r1", Seq: 3}) ||
				got.Reason != "" || got.Before != "" || got.Pushing {
				t.Fatalf("t1 = %+v", got)
			}
			if replies := v.claimReplies(t); len(replies) != 1 || !strings.Contains(replies[0], "Use main.") {
				t.Fatalf("replies %q", replies)
			}
			mustOK(t, v.event("4", "done", "Done again."))
			mustOK(t, v.event("5", "verdict pass", "Good."))
			mustOK(t, v.event("6", "pushed "+pushedSHA, "Pushed it."))
			if got := v.state(t, "t1"); got.State != task.Approved || got.Round != 2 {
				t.Fatalf("t1 = %+v", got)
			}
		})
	}
}

func TestAReturnAfterFeedbackOnAnEscalatedClaimedTaskQueuesIt(t *testing.T) {
	v := claimedIn(t, task.Working, 1, false)
	v.withDrops(t)
	mustOK(t, v.event("1", "escalated", "Stuck."))
	mustOK(t, v.run("lead", "", "task feedback", "Use main.", "t1"))

	mustOK(t, v.claim("claim return", "r1"))

	if got := v.state(t, "t1"); got.State != task.Queued || !slices.Equal(got.Pending, []string{"Use main."}) {
		t.Fatalf("t1 = %+v", got)
	}
}

func TestFeedbackKeepsAnEscalatedTaskWithoutAClaim(t *testing.T) {
	v := claimEnv(t, claimable)
	v.change(t, func(tk *task.Task) { tk.Escalate("Stuck.") })

	mustOK(t, v.run("lead", "", "task feedback", "Use main.", "t1"))

	if got := v.state(t, "t1"); got.State != task.Escalated || got.Before != task.Queued || got.Reason != "Stuck." {
		t.Fatalf("t1 = %+v", got)
	}
}

// unsavingStore fails each Save.
const pushedSHA = "0123456789abcdef0123456789abcdef01234567"

func TestPushedApprovesTheTaskAndEndsTheClaim(t *testing.T) {
	v := claimedIn(t, task.Review, 1, true)
	v.change(t, func(tk *task.Task) {
		tk.Pending, tk.Lease = []string{"Rename it."}, "old"
		tk.Blocked = task.Block{Agent: "worker-t1", Text: "Push?", Worker: true}
	})
	v.ws.confirmSHA = pushedSHA

	mustOK(t, v.event("1", "pushed "+pushedSHA, "Pushed it."))

	tk := v.state(t, "t1")
	if tk.State != task.Approved || tk.Claim != (task.Claim{}) || len(tk.Pending) != 0 || tk.Blocked != (task.Block{}) {
		t.Fatalf("t1 = %+v", tk)
	}
	if tk.Note != "Pushed it." || tk.Pushed != "Pushed it." || tk.Lease != pushedSHA || !slices.Equal(v.ws.fetched, []string{pushedSHA}) {
		t.Fatalf("t1 = %+v, fetched %q", tk, v.ws.fetched)
	}
	notes := v.inbox(t, "lead")
	if len(notes) != 1 || !strings.Contains(notes[0].Body, "Task t1 is approved.") {
		t.Fatalf("notes %+v", notes)
	}
}

func TestAFailedGitStepOfPushedAsksForTheEventAgain(t *testing.T) {
	cases := map[string]struct {
		tip      string
		fetchErr error
		mention  string
	}{
		"another tip":    {strings.Repeat("f", 40), nil, "not at " + pushedSHA},
		"a failed fetch": {pushedSHA, errors.New("branch is checked out in worktree /w"), "worktree /w"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			v := claimedIn(t, task.Review, 1, true)
			v.ws.confirmSHA, v.ws.fetchErr = c.tip, c.fetchErr
			logged, want := v.logLines(), v.outcome(t)

			a := v.event("1", "pushed "+pushedSHA, "Pushed it.")

			if !a.Retry || !strings.Contains(a.Error, c.mention) || v.outcome(t) != want {
				t.Fatalf("answer %+v, t1 %s", a, v.outcome(t))
			}
			if got := strings.Join(logged(), "\n"); !strings.Contains(got, c.mention) {
				t.Errorf("log %q", got)
			}
		})
	}
}

func TestPushedRefusesAnotherFormOfCommit(t *testing.T) {
	v := claimedIn(t, task.Review, 1, true)
	for _, event := range []string{"pushed", "pushed abc123", "pushed " + strings.ToUpper(pushedSHA)} {
		if a := v.event("1", event, ""); a.OK || a.Retry || !strings.Contains(a.Error, "is no commit") {
			t.Errorf("%s: %+v", event, a)
		}
	}
}

type unsavingStore struct{ store.Store }

func (unsavingStore) Save(task.Task) error { return errors.New("disk full") }

func TestAFailedSaveAsksForTheEventAgain(t *testing.T) {
	v := claimedIn(t, task.Working, 0, false)
	want := v.outcome(t)
	v.restart(unsavingStore{v.st})

	a := v.event("1", "blocked worker", "Which branch?")

	if a.OK || !a.Retry || v.outcome(t) != want {
		t.Fatalf("answer %+v, t1 %s", a, v.outcome(t))
	}
}

func TestAFailureAfterTheSaveAnswersWithAWarning(t *testing.T) {
	v := claimedIn(t, task.Working, 0, false)
	logged := v.logLines()
	v.l.notifyErr = errors.New("no pane")

	a := v.event("1", "escalated", "Stuck.")

	if !a.OK || !strings.Contains(a.Warning, "no pane") || v.state(t, "t1").State != task.Escalated {
		t.Fatalf("answer %+v", a)
	}
	if got := strings.Join(logged(), "\n"); !strings.Contains(got, "applied, but: no pane") {
		t.Errorf("log %q", got)
	}
}

func TestClaimTakeMovesAQueuedTaskToWorkingAndStartsNoSession(t *testing.T) {
	v := claimEnv(t, claimable)
	mustOK(t, v.run("lead", "", "task feedback", "Keep it small.", "t1"))

	a := v.claim("claim take", "r1")

	want := "{\n  \"branch\": \"feat/t1-title\",\n  \"existing\": false,\n  \"push_url\": \"/srv/origin.git\",\n" +
		"  \"workspace\": \"\",\n  \"feedback\": [\n    \"Keep it small.\"\n  ]\n}\n"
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
		{"a reopened task with no branch", claimable, "has no branch", func(tk *task.Task) { tk.Reopened = true }},
		{"a reopened task with no push URL", claimable, "has no push URL", func(tk *task.Task) { tk.Reopened, tk.Branch = true, "feat/x" }},
		{"a push hold", claimable + "\n## Push\n\nhold\n", "holds its push", nil},
		{"a list", claimable, "default process", func(tk *task.Task) { tk.List = "build" }},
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

// reopened returns an environment whose t1 a program pushed, and which feedback then reopened.
func reopened(t *testing.T) env {
	t.Helper()
	v := claimedIn(t, task.Review, 1, true)
	v.ws.confirmSHA = pushedSHA
	mustOK(t, v.event("1", "pushed "+pushedSHA, "Pushed it."))
	mustOK(t, v.run("", "", "task feedback", "Rebase it.", "t1"))
	return v
}

func TestAReopenedTaskWithPushedWorkIsClaimedAgainAndApproved(t *testing.T) {
	v := reopened(t)
	tip := strings.Repeat("a", 40)
	v.ws.confirmSHA = tip

	a := v.claim("claim take", "r1")

	mustOK(t, a)
	want := "{\n  \"branch\": \"feat/t1-title\",\n  \"existing\": true,\n  \"push_url\": \"/srv/origin.git\",\n" +
		"  \"workspace\": \"\",\n  \"feedback\": [\n    \"Rebase it.\"\n  ]\n}\n"
	if got := v.state(t, "t1"); a.Text != want || got.State != task.Working || got.Lease != tip || got.Round != 1 {
		t.Fatalf("answer %+v, t1 %+v", a, got)
	}
	for i, event := range []string{"done", "verdict pass", "pushed " + tip} {
		mustOK(t, v.event(strconv.Itoa(i+1), event, "Again."))
	}
	if got := v.state(t, "t1"); got.State != task.Approved || got.Round != 2 || len(got.Pending) != 0 {
		t.Fatalf("t1 = %+v", got)
	}
}

func TestClaimTakeRefusesAReopenedTaskWithWorkOnThisMachineOnly(t *testing.T) {
	cases := map[string]struct {
		change  func(env, *task.Task)
		mention string
	}{
		"a lacking tip":            {func(v env, _ *task.Task) { v.ws.pushedErr = errors.New("lacks a commit") }, "lacks a commit"},
		"a gone remote branch":     {func(v env, _ *task.Task) { v.ws.confirmSHA = "" }, "has no branch feat/t1-title"},
		"a silent push URL":        {func(v env, _ *task.Task) { v.ws.confirmErr = errors.New("no answer") }, "no answer"},
		"a workspace":              {func(_ env, tk *task.Task) { tk.Dir = "/work/t1" }, "has a workspace"},
		"a push URL but no branch": {func(_ env, tk *task.Task) { tk.Branch = "" }, "has no branch"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			v := reopened(t)
			v.change(t, func(tk *task.Task) { c.change(v, tk) })

			mustFail(t, v.claim("claim take", "r2"), c.mention)

			if got := v.state(t, "t1"); got.Claim != (task.Claim{}) || got.State != task.Queued {
				t.Fatalf("t1 = %+v", got)
			}
		})
	}
}

func TestStatusShowsAReopenedTaskThatMayBeClaimedWithNoWait(t *testing.T) {
	v := reopened(t)

	if got := v.wait(t, "t1"); got.Kind != "" {
		t.Fatalf("wait %+v\n%s", got, v.status(t))
	}
	v.statusShows(t, "t1", "queued")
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
