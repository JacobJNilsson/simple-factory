package task

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/process"
)

// Active reports whether a task in this state is active: a worker or a reviewer works on the task.
//
// The transition methods below keep these invariants:
//  1. Before is not empty only in escalated.
//  2. Pushing holds only in review, or in escalated with Before set to review. The engine clears it with LeavePush when the task leaves its push agent.
//  3. No transition clears Reopened.
//  4. A transition that starts or resumes a worker empties Pending. Every other transition keeps or extends it.
//  5. Round grows only in StartReview, FailCheck and CountRound.
//  6. Reason is not empty only in escalated.
//  7. Blocked is zero in escalated and cancelled.
//  8. SlotWait is zero outside working, review and feedback.
//  9. StartWork and Cancel empty Gone. Escalate and Resume keep it, so a resumed task with a gone session counts only after its wake.
//  10. Claim is zero outside working, review, feedback and escalated.
//
// The methods do no I/O and do not check the source state. The engine guards each command before it calls one.
// Allows checks a command against the state before the engine calls a transition.
func (s State) Active() bool {
	return s == Working || s == Review || s == Feedback
}

// HoldsSlot reports whether the task counts toward max_workers and max_workers_machine.
// State.Active decides everything else about an active task.
func (t Task) HoldsSlot() bool {
	return t.State.Active() && t.Claim.Ref == "" && t.SlotWait.IsZero() && !t.Blocked.Worker && !t.Pushing && t.Gone == ""
}

// AwaitsPush reports whether the task is in review and waits for its worker to report a push.
// An escalated task keeps Pushing and does not wait.
func (t Task) AwaitsPush() bool { return t.State == Review && t.Pushing }

// AwaitsVerdict reports whether the task is in review and does not wait for a push.
// It is also true while sfy runs a check of that review, when no reviewer session works on the verdict.
func (t Task) AwaitsVerdict() bool { return t.State == Review && !t.Pushing }

// Action is a command that a task's state allows or refuses.
type Action int

// The actions that Allows checks.
const (
	ActEdit Action = iota
	ActQueue
	ActCancel
	ActComplete
	ActIntegrate
	ActArchive
	ActResume
	ActRelease
	ActEscalate
	// ActReportWork is a worker's done or progress report.
	ActReportWork
	// ActReportBlocked is a worker's blocked report. A reviewer's blocked report is an ActVerdict.
	ActReportBlocked
	ActReportPushed
	ActVerdict
	// ActRuns asks whether the task's state lets a worker session run.
	ActRuns
)

// allowedStates maps each action to the states that allow it, in the order that the error of Allows names them.
var allowedStates = map[Action][]State{
	ActEdit:          {New, Queued, Working, Review, Feedback, Escalated},
	ActQueue:         {New},
	ActCancel:        {New, Queued, Working, Review, Feedback, Held, Approved, Escalated},
	ActComplete:      {Approved},
	ActIntegrate:     {Approved},
	ActArchive:       {Done, Cancelled},
	ActResume:        {Escalated},
	ActRelease:       {Held},
	ActEscalate:      {New, Queued, Working, Review, Feedback},
	ActReportWork:    {Working, Feedback},
	ActReportBlocked: {Working, Feedback, Review},
	ActReportPushed:  {Review},
	ActVerdict:       {Review},
	ActRuns:          {Working, Review, Feedback},
}

// Allows returns nil when the task's state allows the action, and otherwise an error that names the states that do.
// A task in review allows a blocked report only while it waits for a push.
func (t Task) Allows(a Action) error {
	states := allowedStates[a]
	if a == ActReportBlocked && t.AwaitsVerdict() {
		states = allowedStates[ActReportWork]
	}
	if slices.Contains(states, t.State) {
		return nil
	}
	names := make([]string, len(states))
	for i, s := range states {
		names[i] = string(s)
	}
	return fmt.Errorf("task %s is %s, and this command needs %s", t.ID, t.State, strings.Join(names, " or "))
}

// Queue moves a new task to queued.
func (t *Task) Queue() { t.State = Queued }

// StartWork moves a queued task to working in the workspace dir. The new worker reads the pending feedback, so it empties.
func (t *Task) StartWork(dir string) {
	t.State, t.Dir, t.Pending, t.SlotWait, t.Gone = Working, dir, nil, time.Time{}, ""
}

// TakeClaim moves a queued task to working at the agent at, with a claim of ref. It keeps Pending for the worker after a return.
func (t *Task) TakeClaim(ref string, at process.Position) {
	t.State, t.Claim, t.SlotWait, t.Gone = Working, Claim{Ref: ref}, time.Time{}, ""
	t.MoveTo(at)
}

// ReturnClaim ends the claim of a task. An active task moves to queued, and an escalated task returns to queued at its resume.
func (t *Task) ReturnClaim() {
	if t.State == Escalated {
		t.Before = Queued
	} else {
		t.State = Queued
	}
	t.Claim, t.Blocked, t.Pushing, t.SlotWait, t.Gone = Claim{}, Block{}, false, time.Time{}, ""
}

// RequeueAfterFailedStart moves a task whose worker did not start back to queued, with the feedback that the worker did not read.
// It also forgets the workspace when removed is true. It keeps Branch, Lease and PushURL.
func (t *Task) RequeueAfterFailedStart(pending []string, removed bool) {
	t.State, t.Pending, t.SlotWait = Queued, pending, time.Time{}
	if removed {
		t.Dir = ""
	}
}

// StartReview moves a working or feedback task to review and counts the round.
func (t *Task) StartReview() {
	t.State = Review
	t.Round++
}

// EnterReview moves a task to review without a new round, for a reviewer that counts no round.
func (t *Task) EnterReview() { t.State = Review }

// CountRound counts a round for a branch or an agent of the process that counts one. The state stays.
func (t *Task) CountRound() { t.Round++ }

// FailCheck moves a working or feedback task to feedback after a failed check, and counts the failure as a round.
func (t *Task) FailCheck() {
	t.Round++
	t.State = Feedback
}

// FailReview moves a task in review to feedback after a failed verdict. The round stays.
func (t *Task) FailReview() { t.State = Feedback }

// AwaitPush marks a task in review as waiting for its worker to push.
func (t *Task) AwaitPush() { t.Pushing = true }

// LeavePush marks a task that left its push step as waiting for no push. The operator's release covered that push only, so the hold returns.
func (t *Task) LeavePush() {
	t.Pushing, t.Released = false, false
}

// PlaceOnHold moves a task in review to held, since the push waits for the operator.
func (t *Task) PlaceOnHold() {
	t.State, t.Pushing, t.SlotWait = Held, false, time.Time{}
}

// ReleasePush moves a held task back to review, with the push flag and the release set.
func (t *Task) ReleasePush() {
	t.State, t.Released, t.Pushing = Review, true, true
}

// Approve moves a task in review to approved. A task that waited for a push no longer waits, and a claim ends.
func (t *Task) Approve() {
	t.State, t.Pushing, t.SlotWait, t.Claim = Approved, false, time.Time{}, Claim{}
}

// Complete moves an approved task to done.
func (t *Task) Complete() { t.State = Done }

// Cancel moves any task that is not done or cancelled to cancelled.
func (t *Task) Cancel() {
	t.State, t.Before, t.Pushing, t.Released = Cancelled, "", false, false
	t.Reason, t.Blocked, t.SlotWait, t.Gone, t.Claim = "", Block{}, time.Time{}, "", Claim{}
}

// Archivable reports whether the task is done or cancelled and not yet archived.
func (t Task) Archivable() bool {
	return !t.Archived && (t.State == Done || t.State == Cancelled)
}

// Archive hides a done or cancelled task from the default views.
func (t *Task) Archive() { t.Archived = true }

// Escalate moves a task to escalated and records the state that it left and why. The operator answers now, so no agent waits for the lead.
func (t *Task) Escalate(why string) {
	t.Before, t.State, t.Reason, t.Blocked, t.SlotWait = t.State, Escalated, why, Block{}, time.Time{}
}

// Resume returns an escalated task to the state it had before.
// It returns the feedback that the new worker must read, and empties it, when that state is active.
// Otherwise it returns nil and keeps the feedback. A task with no recorded state fails and stays as it is.
func (t *Task) Resume() ([]string, error) {
	if t.Before == "" {
		return nil, fmt.Errorf("task %s has no recorded state to return to", t.ID)
	}
	t.State, t.Before, t.Reason = t.Before, "", ""
	if !t.State.Active() {
		return nil, nil
	}
	pending := t.Pending
	t.Pending = nil
	return pending, nil
}

// ReworkClaim moves a claimed task in review or escalated to feedback, so its program changes the result.
func (t *Task) ReworkClaim() {
	t.State, t.Before, t.Reason = Feedback, "", ""
	t.LeavePush()
}

// FeedbackEffect tells the engine what to do after TakeFeedback changed a task.
type FeedbackEffect int

// The effects of TakeFeedback.
const (
	// FeedbackToWorker means the running worker gets the feedback as a message. The task did not change.
	FeedbackToWorker FeedbackEffect = iota
	// FeedbackStopsReviewer means the review ends without a verdict and the task moved to feedback.
	FeedbackStopsReviewer
	// FeedbackEndsSessions means the sessions end because the worker may push. The task moved to queued.
	FeedbackEndsSessions
	// FeedbackKept means no session changes. The task keeps the feedback for its next worker.
	FeedbackKept
)

// TakeFeedback applies the feedback table of the spec for the state of the task and returns what the engine must do.
// A task in new, queued or escalated keeps the state. A task in held, approved, done or cancelled reopens as queued.
// It takes the mode of the agent of the default process that the state is at.
func (t *Task) TakeFeedback(body string) FeedbackEffect {
	mode := ModeReopen
	switch t.State {
	case Working, Feedback:
		mode = ModeMessage
	case Review:
		mode = ModeStop
	}
	return t.TakeFeedbackAs(body, mode)
}

// FeedbackMode is what the feedback key of the agent at a task's position asks for.
type FeedbackMode int

// The feedback modes of an agent.
const (
	// ModeMessage gives the feedback to the running worker.
	ModeMessage FeedbackMode = iota
	// ModeStop ends the agent's session and sends the task back to its worker in feedback.
	ModeStop
	// ModeReopen moves the task to queued, so a new worker starts.
	ModeReopen
)

// TakeFeedbackAs applies feedback as the agent at the task's position asks, and returns what the engine must do.
// A task in new, queued or escalated keeps the state, and a done or cancelled task reopens, whatever the mode.
// A task whose hold the operator released reopens too, so the new worker starts without push permission and the hold returns.
func (t *Task) TakeFeedbackAs(body string, mode FeedbackMode) FeedbackEffect {
	switch {
	case t.State == New || t.State == Queued || t.State == Escalated:
		t.Pending = append(t.Pending, body)
		return FeedbackKept
	case t.State == Done || t.State == Cancelled:
		mode = ModeReopen
	case t.State == Review && t.Released:
		t.State, t.Pushing, t.Released, t.Reopened, t.SlotWait = Queued, false, false, true, time.Time{}
		t.Pending = append(t.Pending, body)
		return FeedbackEndsSessions
	}
	switch mode {
	case ModeMessage:
		return FeedbackToWorker
	case ModeStop:
		t.State, t.Pushing = Feedback, false
		return FeedbackStopsReviewer
	}
	active := t.State.Active()
	t.State, t.Archived, t.Reopened, t.Pushing, t.Released, t.SlotWait = Queued, false, true, false, false, time.Time{}
	t.Pending = append(t.Pending, body)
	if active {
		return FeedbackEndsSessions
	}
	return FeedbackKept
}
