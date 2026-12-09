package task_test

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/task"
)

func TestTransitionsSetTheirFields(t *testing.T) {
	tests := []struct {
		name   string
		before task.Task
		call   func(*task.Task)
		after  task.Task
	}{
		{"queue", task.Task{State: task.New}, (*task.Task).Queue, task.Task{State: task.Queued}},
		{"start work", task.Task{State: task.Queued, Pending: []string{"a", "b"}, Gone: "worker-t1"}, func(t *task.Task) { t.StartWork("/w") },
			task.Task{State: task.Working, Dir: "/w"}},
		{"requeue and forget the dir", task.Task{State: task.Working, Dir: "/w", Branch: "b", Lease: "l"},
			func(t *task.Task) { t.RequeueAfterFailedStart([]string{"a"}, true) },
			task.Task{State: task.Queued, Pending: []string{"a"}, Branch: "b", Lease: "l"}},
		{"requeue and keep the dir", task.Task{State: task.Working, Dir: "/w"},
			func(t *task.Task) { t.RequeueAfterFailedStart(nil, false) },
			task.Task{State: task.Queued, Dir: "/w"}},
		{"start review from working", task.Task{State: task.Working, Round: 1}, (*task.Task).StartReview, task.Task{State: task.Review, Round: 2}},
		{"start review from feedback", task.Task{State: task.Feedback}, (*task.Task).StartReview, task.Task{State: task.Review, Round: 1}},
		{"fail check", task.Task{State: task.Working}, (*task.Task).FailCheck, task.Task{State: task.Feedback, Round: 1}},
		{"fail review", task.Task{State: task.Review, Round: 1}, (*task.Task).FailReview, task.Task{State: task.Feedback, Round: 1}},
		{"await push", task.Task{State: task.Review}, (*task.Task).AwaitPush, task.Task{State: task.Review, Pushing: true}},
		{"hold", task.Task{State: task.Review, Pushing: true}, (*task.Task).PlaceOnHold, task.Task{State: task.Held}},
		{"release push", task.Task{State: task.Held}, (*task.Task).ReleasePush, task.Task{State: task.Review, Released: true, Pushing: true}},
		{"approve", task.Task{State: task.Review, Pushing: true, Released: true}, (*task.Task).Approve, task.Task{State: task.Approved, Released: true}},
		{"complete", task.Task{State: task.Approved}, (*task.Task).Complete, task.Task{State: task.Done}},
		{"archive", task.Task{State: task.Done}, (*task.Task).Archive, task.Task{State: task.Done, Archived: true}},
		{"cancel an escalated task", task.Task{State: task.Escalated, Before: task.Working, Gone: "worker-t1"}, (*task.Task).Cancel, task.Task{State: task.Cancelled}},
		{"escalate keeps the gone session", task.Task{State: task.Working, Gone: "worker-t1"}, escalate,
			task.Task{State: task.Escalated, Before: task.Working, Reason: "Needs a decision.", Gone: "worker-t1"}},
		{"resume keeps the gone session", task.Task{State: task.Escalated, Before: task.Working, Gone: "worker-t1"}, func(t *task.Task) { _, _ = t.Resume() },
			task.Task{State: task.Working, Gone: "worker-t1"}},
	}
	for _, from := range []task.State{task.New, task.Queued, task.Working, task.Review, task.Feedback} {
		tests = append(tests, struct {
			name   string
			before task.Task
			call   func(*task.Task)
			after  task.Task
		}{"escalate from " + string(from), task.Task{State: from}, escalate, task.Task{State: task.Escalated, Before: from, Reason: "Needs a decision."}})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.before
			tt.call(&got)
			if !reflect.DeepEqual(got, tt.after) {
				t.Errorf("got %+v, want %+v", got, tt.after)
			}
		})
	}
}

// escalate escalates a task with the reason that the escalation rows expect.
func escalate(t *task.Task) { t.Escalate("Needs a decision.") }

// block is an open blocked report that the rows below start from.
var block = task.Block{Agent: "worker-t1", Text: "Which branch?", Since: time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)}

// waited is a slot wait that the rows below start from, so a transition out of the active states must clear it.
var waited = time.Date(2026, 11, 15, 12, 5, 0, 0, time.UTC)

func TestEscalateResumeAndCancelSetTheReasonAndTheBlock(t *testing.T) {
	resume := func(t *task.Task) { _, _ = t.Resume() }
	tests := []struct {
		name   string
		before task.Task
		call   func(*task.Task)
		after  task.Task
	}{
		{"escalate records the reason and clears the block", task.Task{State: task.Working, Blocked: block}, escalate,
			task.Task{State: task.Escalated, Before: task.Working, Reason: "Needs a decision."}},
		{"resume clears the reason", task.Task{State: task.Escalated, Before: task.Working, Reason: "Needs a decision."}, resume,
			task.Task{State: task.Working}},
		{"a failed resume keeps the reason", task.Task{State: task.Escalated, Reason: "Needs a decision."}, resume,
			task.Task{State: task.Escalated, Reason: "Needs a decision."}},
		{"cancel clears the block", task.Task{State: task.Review, Blocked: block}, (*task.Task).Cancel,
			task.Task{State: task.Cancelled}},
		{"cancel clears the reason", task.Task{State: task.Escalated, Before: task.Queued, Reason: "Needs a decision."}, (*task.Task).Cancel,
			task.Task{State: task.Cancelled}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.before
			tt.call(&got)
			if !reflect.DeepEqual(got, tt.after) {
				t.Errorf("got %+v, want %+v", got, tt.after)
			}
		})
	}
}

func TestTakeFeedbackFollowsTheStateTable(t *testing.T) {
	reopened := task.Task{State: task.Queued, Reopened: true, Pending: []string{"fb"}}
	tests := []struct {
		name   string
		before task.Task
		effect task.FeedbackEffect
		after  task.Task
	}{
		{"new", task.Task{State: task.New}, task.FeedbackKept, task.Task{State: task.New, Pending: []string{"fb"}}},
		{"queued", task.Task{State: task.Queued, Pending: []string{"old"}}, task.FeedbackKept, task.Task{State: task.Queued, Pending: []string{"old", "fb"}}},
		{"working", task.Task{State: task.Working}, task.FeedbackToWorker, task.Task{State: task.Working}},
		{"feedback", task.Task{State: task.Feedback}, task.FeedbackToWorker, task.Task{State: task.Feedback}},
		{"review", task.Task{State: task.Review, Pushing: true}, task.FeedbackStopsReviewer, task.Task{State: task.Feedback}},
		{"review after release", task.Task{State: task.Review, Pushing: true, Released: true}, task.FeedbackEndsSessions, reopened},
		{"escalated", task.Task{State: task.Escalated, Before: task.Review}, task.FeedbackKept,
			task.Task{State: task.Escalated, Before: task.Review, Pending: []string{"fb"}}},
		{"held", task.Task{State: task.Held}, task.FeedbackKept, reopened},
		{"approved", task.Task{State: task.Approved, Released: true}, task.FeedbackKept, reopened},
		{"done", task.Task{State: task.Done, Archived: true}, task.FeedbackKept, reopened},
		{"cancelled", task.Task{State: task.Cancelled, Pushing: true, Released: true}, task.FeedbackKept, reopened},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.before
			if effect := got.TakeFeedback("fb"); effect != tt.effect {
				t.Errorf("effect %v, want %v", effect, tt.effect)
			}
			if !reflect.DeepEqual(got, tt.after) {
				t.Errorf("got %+v, want %+v", got, tt.after)
			}
		})
	}
}

func TestResumeReturnsTheEarlierState(t *testing.T) {
	pending := []string{"a"}
	tests := []struct {
		name        string
		before      task.Task
		wantPending []string
		after       task.Task
	}{
		{"queued", task.Task{State: task.Escalated, Before: task.Queued, Round: 2, Pending: pending}, nil,
			task.Task{State: task.Queued, Round: 2, Pending: pending}},
		{"working", task.Task{State: task.Escalated, Before: task.Working, Pending: pending}, pending, task.Task{State: task.Working}},
		{"review", task.Task{State: task.Escalated, Before: task.Review, Pushing: true, Round: 1}, nil,
			task.Task{State: task.Review, Pushing: true, Round: 1}},
		{"feedback", task.Task{State: task.Escalated, Before: task.Feedback, Round: 3, Pending: pending}, pending,
			task.Task{State: task.Feedback, Round: 3}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.before
			p, err := got.Resume()
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(p, tt.wantPending) {
				t.Errorf("pending %v, want %v", p, tt.wantPending)
			}
			if !reflect.DeepEqual(got, tt.after) {
				t.Errorf("got %+v, want %+v", got, tt.after)
			}
		})
	}
}

func TestResumeWithoutAnEarlierStateFails(t *testing.T) {
	in := task.Task{ID: "t4", State: task.Escalated, Pending: []string{"a"}}
	got := in
	_, err := got.Resume()
	if err == nil || err.Error() != "task t4 has no recorded state to return to" {
		t.Fatalf("error %v", err)
	}
	if !reflect.DeepEqual(got, in) {
		t.Errorf("task changed: %+v", got)
	}
}

func TestCancelClearsThePushFlags(t *testing.T) {
	for _, in := range []task.Task{
		{State: task.Review, Pushing: true, Released: true},
		{State: task.Escalated, Before: task.Review, Pushing: true},
	} {
		in.Cancel()
		want := task.Task{State: task.Cancelled}
		if !reflect.DeepEqual(in, want) {
			t.Errorf("got %+v, want %+v", in, want)
		}
	}
}

// TestActiveAndHoldsSlot checks which states are active and which tasks hold a slot. Each row maps a state to both answers.
func TestActiveAndHoldsSlot(t *testing.T) {
	for _, tc := range []struct {
		state            task.State
		active, holdSlot bool
	}{
		{state: task.New, active: false, holdSlot: false},
		{state: task.Queued, active: false, holdSlot: false},
		{state: task.Working, active: true, holdSlot: true},
		{state: task.Review, active: true, holdSlot: true},
		{state: task.Feedback, active: true, holdSlot: true},
		{state: task.Held, active: false, holdSlot: false},
		{state: task.Approved, active: false, holdSlot: false},
		{state: task.Done, active: false, holdSlot: false},
		{state: task.Escalated, active: false, holdSlot: false},
		{state: task.Cancelled, active: false, holdSlot: false},
	} {
		if got := tc.state.Active(); got != tc.active {
			t.Errorf("%s: Active is %v", tc.state, got)
		}
		if got := (task.Task{State: tc.state}).HoldsSlot(); got != tc.holdSlot {
			t.Errorf("%s: HoldsSlot is %v", tc.state, got)
		}
	}
}

// TestAwaitsPushAndAwaitsVerdict checks that only a task in review waits, and that the push flag picks which wait it is.
// An escalated task keeps the flag and waits for neither.
func TestAwaitsPushAndAwaitsVerdict(t *testing.T) {
	for _, tc := range []struct {
		name          string
		task          task.Task
		push, verdict bool
	}{
		{name: "review", task: task.Task{State: task.Review}, push: false, verdict: true},
		{name: "review with the push flag", task: task.Task{State: task.Review, Pushing: true}, push: true, verdict: false},
		{name: "working", task: task.Task{State: task.Working}, push: false, verdict: false},
		{name: "escalated with the push flag", task: task.Task{State: task.Escalated, Before: task.Review, Pushing: true}, push: false, verdict: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			push := tc.task.AwaitsPush()
			if push != tc.push {
				t.Errorf("AwaitsPush is %v, want %v", push, tc.push)
			}

			verdict := tc.task.AwaitsVerdict()
			if verdict != tc.verdict {
				t.Errorf("AwaitsVerdict is %v, want %v", verdict, tc.verdict)
			}
		})
	}
}

// TestAllows checks every action against every state, with and without the push flag.
// The needs text of a row names the allowed states, and a refused command gets that text in its error.
// A blocked report has a second text, for a task in review that waits for no push.
func TestAllows(t *testing.T) {
	states := []task.State{task.New, task.Queued, task.Working, task.Review, task.Feedback,
		task.Held, task.Approved, task.Done, task.Escalated, task.Cancelled}
	for _, tc := range []struct {
		name             string
		action           task.Action
		needs            string
		verdictWaitNeeds string // empty when the push flag changes nothing
	}{
		{name: "edit", action: task.ActEdit, needs: "new or queued or working or review or feedback or escalated"},
		{name: "queue", action: task.ActQueue, needs: "new"},
		{name: "cancel", action: task.ActCancel, needs: "new or queued or working or review or feedback or held or approved or escalated"},
		{name: "complete", action: task.ActComplete, needs: "approved"},
		{name: "integrate", action: task.ActIntegrate, needs: "approved"},
		{name: "archive", action: task.ActArchive, needs: "done or cancelled"},
		{name: "resume", action: task.ActResume, needs: "escalated"},
		{name: "release", action: task.ActRelease, needs: "held"},
		{name: "escalate", action: task.ActEscalate, needs: "new or queued or working or review or feedback"},
		{name: "report work", action: task.ActReportWork, needs: "working or feedback"},
		{name: "report blocked", action: task.ActReportBlocked, needs: "working or feedback or review", verdictWaitNeeds: "working or feedback"},
		{name: "report pushed", action: task.ActReportPushed, needs: "review"},
		{name: "verdict", action: task.ActVerdict, needs: "review"},
		{name: "runs", action: task.ActRuns, needs: "working or review or feedback"},
	} {
		for _, state := range states {
			for _, pushing := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s in %s, pushing %t", tc.name, state, pushing), func(t *testing.T) {
					needs := tc.needs
					if tc.verdictWaitNeeds != "" && state == task.Review && !pushing {
						needs = tc.verdictWaitNeeds
					}
					want := ""
					if !slices.Contains(strings.Split(needs, " or "), string(state)) {
						want = fmt.Sprintf("task t1 is %s, and this command needs %s", state, needs)
					}

					err := task.Task{ID: "t1", State: state, Pushing: pushing}.Allows(tc.action)

					got := ""
					if err != nil {
						got = err.Error()
					}
					if got != want {
						t.Errorf("Allows returned %q, want %q", got, want)
					}
				})
			}
		}
	}
}

func TestATaskThatWaitsForASlotHoldsNone(t *testing.T) {
	tk := task.Task{State: task.Working, SlotWait: waited}

	if tk.HoldsSlot() {
		t.Error("HoldsSlot is true for a task with a slot wait")
	}
}

func TestATaskWhoseWaitedOnSessionIsGoneHoldsNoSlot(t *testing.T) {
	tk := task.Task{State: task.Working, Gone: "worker-t1"}

	if tk.HoldsSlot() {
		t.Error("HoldsSlot is true for a task with a gone session")
	}
}

// checkReasonAndBlock fails when tk breaks invariants 6, 7 or 8 of the lifecycle methods.
func checkReasonAndBlock(t *testing.T, tk task.Task) {
	t.Helper()
	if !tk.SlotWait.IsZero() && !tk.State.Active() {
		t.Errorf("SlotWait is set in %s", tk.State)
	}
	if tk.Reason != "" && tk.State != task.Escalated {
		t.Errorf("Reason is %q in %s", tk.Reason, tk.State)
	}
	if tk.Blocked != (task.Block{}) && (tk.State == task.Escalated || tk.State == task.Cancelled) {
		t.Errorf("Blocked is %+v in %s", tk.Blocked, tk.State)
	}
}

// checkInvariants fails when tk breaks invariants 1 or 2 of the lifecycle methods. Invariants 3 and 4 need the task before, so the caller checks them.
func checkInvariants(t *testing.T, tk task.Task) {
	t.Helper()
	if tk.Before != "" && tk.State != task.Escalated {
		t.Errorf("Before is %q in %s", tk.Before, tk.State)
	}
	if tk.Pushing && tk.State != task.Review && (tk.State != task.Escalated || tk.Before != task.Review) {
		t.Errorf("Pushing is set in %s with Before %q", tk.State, tk.Before)
	}
}

func TestTransitionsKeepTheInvariants(t *testing.T) {
	calls := map[string]func(*task.Task){
		"queue":    (*task.Task).Queue,
		"start":    func(t *task.Task) { t.StartWork("/w") },
		"requeue":  func(t *task.Task) { t.RequeueAfterFailedStart([]string{"x"}, true) },
		"review":   (*task.Task).StartReview,
		"check":    (*task.Task).FailCheck,
		"fail":     (*task.Task).FailReview,
		"await":    (*task.Task).AwaitPush,
		"hold":     (*task.Task).PlaceOnHold,
		"release":  (*task.Task).ReleasePush,
		"approve":  (*task.Task).Approve,
		"complete": (*task.Task).Complete,
		"cancel":   (*task.Task).Cancel,
		"archive":  (*task.Task).Archive,
		"escalate": escalate,
		"resume":   func(t *task.Task) { _, _ = t.Resume() },
		"feedback": func(t *task.Task) { t.TakeFeedback("fb") },
	}
	sources := map[string][]task.Task{
		"queue":    {{State: task.New}},
		"start":    {{State: task.Queued, Pending: []string{"a"}, SlotWait: waited}},
		"requeue":  {{State: task.Working, Dir: "/w", SlotWait: waited}},
		"review":   {{State: task.Working}, {State: task.Feedback}},
		"check":    {{State: task.Working}, {State: task.Feedback}},
		"fail":     {{State: task.Review}},
		"await":    {{State: task.Review}},
		"hold":     {{State: task.Review, Pushing: true, SlotWait: waited}},
		"release":  {{State: task.Held}},
		"approve":  {{State: task.Review, Pushing: true, SlotWait: waited}},
		"complete": {{State: task.Approved}},
		"cancel": {{State: task.New}, {State: task.Escalated, Before: task.Working, Reason: "x"}, {State: task.Review, Pushing: true, Released: true, Blocked: block, SlotWait: waited},
			{State: task.Escalated, Before: task.Review, Pushing: true}},
		"archive": {{State: task.Done}, {State: task.Cancelled}},
		"escalate": {{State: task.New}, {State: task.Queued}, {State: task.Working, Blocked: block, SlotWait: waited}, {State: task.Review, Pushing: true},
			{State: task.Feedback, SlotWait: waited}},
		"resume": {{State: task.Escalated, Before: task.Review, Pushing: true, Reason: "x"}, {State: task.Escalated, Before: task.Working, Pending: []string{"a"}}},
		"feedback": {{State: task.New}, {State: task.Queued}, {State: task.Working, SlotWait: waited}, {State: task.Review, Pushing: true},
			{State: task.Review, Pushing: true, Released: true, Reopened: true, SlotWait: waited},
			{State: task.Feedback}, {State: task.Held, Push: task.PushHold}, {State: task.Approved}, {State: task.Done}, {State: task.Escalated, Before: task.Review, Pushing: true}, {State: task.Cancelled}},
	}
	for name, call := range calls {
		for _, from := range sources[name] {
			t.Run(name+" from "+string(from.State), func(t *testing.T) {
				got := from
				call(&got)
				checkInvariants(t, got)
				checkReasonAndBlock(t, got)
				if from.Reopened && !got.Reopened {
					t.Error("Reopened was cleared")
				}
				if len(got.Pending) < len(from.Pending) && name != "start" && name != "resume" {
					t.Errorf("Pending shrank from %v to %v", from.Pending, got.Pending)
				}
			})
		}
	}
}
