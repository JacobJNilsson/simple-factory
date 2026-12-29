package engine

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/JacobJNilsson/simple-factory/internal/drop"
	"github.com/JacobJNilsson/simple-factory/internal/process"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// claimRef limits a ref to the form of a drop's Id.
var claimRef = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// taken is what sfy claim take prints.
type taken struct {
	Branch   string `json:"branch"`
	Existing bool   `json:"existing"`
	PushURL  string `json:"push_url"`
	// Workspace is the folder for the result of a task with no repo, and empty for a task with a repo.
	Workspace string   `json:"workspace"`
	Feedback  []string `json:"feedback"`
}

// claimTake moves a ready queued task to working with the claim of a program.
func (e *Engine) claimTake(req protocol.Request) (string, error) {
	t, err := e.load(req)
	if err != nil {
		return "", err
	}
	if err := e.claimable(t); err != nil {
		return "", err
	}
	ref := req.Args[1]
	if !claimRef.MatchString(ref) {
		return "", fmt.Errorf("%q is no claim ref. A ref has 1 to 64 letters, digits, dots, _ and -, and starts with a letter or a digit", ref)
	}
	first, err := e.proc.First(e.sess.startList(t))
	if err != nil {
		return "", err
	}
	if err := e.prepareTake(&t); err != nil {
		return "", err
	}
	t.TakeClaim(ref, first)
	if err := e.save(t); err != nil {
		return "", err
	}
	delete(e.startFails, t.ID)
	var out strings.Builder
	got := taken{Branch: t.Branch, Existing: t.Existing != "" || t.Reopened, PushURL: t.PushURL, Feedback: append([]string{}, t.Pending...)}
	if t.Repo == "" {
		got.Workspace = t.Dir
	}
	err = protocol.WriteJSON(&out, got)
	return out.String(), err
}

// prepareTake fixes in t what a program works on: the folder of a task with no repo, or the branch of a repo task.
func (e *Engine) prepareTake(t *task.Task) error {
	switch {
	case t.Repo == "":
		p, err := e.w.Prepare(*t)
		if err != nil {
			return fmt.Errorf("task %s: %w", t.ID, err)
		}
		t.Dir = p.Dir
		return nil
	case t.Reopened:
		// A reopened task has its branch and push URL, so it reserves nothing.
		lease, err := e.takePushed(*t)
		if err != nil {
			return fmt.Errorf("task %s is reopened and sfy cannot move its branch to the tip at the push URL, so it runs on this machine: %w", t.ID, err)
		}
		t.Lease = lease
	default:
		p, err := e.w.Reserve(*t)
		if err != nil {
			return fmt.Errorf("task %s: %w", t.ID, err)
		}
		t.Branch, t.Lease, t.PushURL = p.Branch, p.Lease, p.PushURL
	}
	if t.PushURL == "" {
		// Reserve created the branch, so the record lets the task's local worker use it.
		return errors.Join(fmt.Errorf("task %s has no push URL, so no program can push its branch", t.ID), e.save(*t))
	}
	return nil
}

// takePushed moves the local task branch to its tip at the push URL, and returns that tip.
// A worker after a returned claim therefore starts at the commit of its lease.
func (e *Engine) takePushed(t task.Task) (string, error) {
	tip, err := e.w.ConfirmRemote(t, t.PushURL)
	if err != nil {
		return "", err
	}
	if tip == "" {
		return "", fmt.Errorf("the push URL has no branch %s", t.Branch)
	}
	return tip, e.w.AdvanceBranch(t, tip)
}

// claimable returns why no program may claim the task, or nil.
// For a reopened task, claimTake also asks the push URL.
func (e *Engine) claimable(t task.Task) error {
	if _, paused := e.paused(); paused {
		return fmt.Errorf("the factory is paused, so no program can claim task %s", t.ID)
	}
	if t.State != task.Queued {
		return fmt.Errorf("task %s is %s, and a claim needs queued", t.ID, t.State)
	}
	tasks, err := e.st.Tasks()
	if err != nil {
		return err
	}
	waiting := t.WaitingOn(tasks)
	switch {
	case len(waiting) > 0:
		return fmt.Errorf("task %s waits for %s", t.ID, strings.Join(waiting, ", "))
	case t.Push == task.PushHold:
		return fmt.Errorf("task %s holds its push, so it runs on this machine", t.ID)
	case t.List != "" || !process.IsDefault(e.proc):
		return fmt.Errorf("task %s does not run the default process, so no program can claim it", t.ID)
	case t.Repo == "":
		return nil
	case t.Dir != "":
		return fmt.Errorf("task %s has a workspace, so it runs on this machine", t.ID)
	case t.Reopened && t.Branch == "":
		return fmt.Errorf("task %s is reopened and has no branch, so it runs on this machine", t.ID)
	case t.Reopened && t.PushURL == "":
		return fmt.Errorf("task %s is reopened and has no push URL, so it runs on this machine", t.ID)
	}
	return nil
}

// claimReturn ends a claim, so the task runs on this machine.
func (e *Engine) claimReturn(req protocol.Request) (string, error) {
	t, err := e.load(req)
	if err != nil {
		return "", err
	}
	if ref := req.Args[1]; t.Claim.Ref == "" || t.Claim.Ref != ref {
		return "", fmt.Errorf("task %s has no claim %q", t.ID, ref)
	}
	t.ReturnClaim()
	return "", e.save(t)
}

// maxEventText is the most bytes of text that one event of a program may carry.
const maxEventText = 1 << 20

// retryError is a failure that changed nothing, so the caller sends the request again.
type retryError struct{ error }

// appliedError is a failure after a command took effect, which the answer gives as a warning.
type appliedError struct{ error }

// claimEvents maps each event of the program that claimed a task to the check of the state that the event needs.
var claimEvents = map[string]func(task.Task) error{
	"progress":         allowsWork,
	"done":             allowsWork,
	"blocked worker":   func(t task.Task) error { return t.Allows(task.ActReportBlocked) },
	"blocked reviewer": needsVerdict,
	"check-failed":     needsVerdict,
	"verdict pass":     allowsPass,
	"verdict fail":     needsVerdict,
	"escalated":        needsActive,
	"pushed":           needsPushWait,
}

// commitID is the form of the sha of the event pushed, in a SHA-1 or a SHA-256 repo.
var commitID = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

func needsPushWait(t task.Task) error {
	if t.Repo == "" {
		return fmt.Errorf("task %s has no repo, so it pushes nothing. The event verdict pass approves it", t.ID)
	}
	if !t.AwaitsPush() {
		return fmt.Errorf("task %s is %s, and this event needs a review that waits for its push", t.ID, t.State)
	}
	return nil
}

func allowsWork(t task.Task) error { return t.Allows(task.ActReportWork) }

func needsVerdict(t task.Task) error {
	if !t.AwaitsVerdict() {
		return fmt.Errorf("task %s is %s, and this event needs a review that waits for its verdict", t.ID, t.State)
	}
	return nil
}

func allowsPass(t task.Task) error {
	if t.Push == task.PushHold {
		return fmt.Errorf("task %s holds its push, so no program may pass its review", t.ID)
	}
	return needsVerdict(t)
}

func needsActive(t task.Task) error {
	if !t.State.Active() {
		return fmt.Errorf("task %s is %s, and this event needs working, review or feedback", t.ID, t.State)
	}
	return nil
}

// claimReport applies one event of the program that claimed a task. It starts no session and runs no check.
func (e *Engine) claimReport(req protocol.Request) (string, error) {
	if len(req.Args) < 4 {
		return "", errors.New("claim report needs a task id, a ref, a number and an event")
	}
	t, err := e.st.Task(req.Args[0])
	if errors.Is(err, store.ErrNotFound) {
		return "", fmt.Errorf("no task %q", req.Args[0])
	}
	if err != nil {
		return "", &retryError{err}
	}
	if ref := req.Args[1]; t.Claim.Ref == "" || t.Claim.Ref != ref {
		return "", fmt.Errorf("task %s has no claim %q", t.ID, ref)
	}
	seq, err := strconv.Atoi(req.Args[2])
	if err != nil || seq < 1 {
		return "", fmt.Errorf("%q is no event number. It is a whole number of 1 or more", req.Args[2])
	}
	// The program sends an event again when it got no answer, so an applied number changes nothing.
	if seq <= t.Claim.Seq {
		return "", nil
	}
	name := strings.Join(req.Args[3:], " ")
	// Only pushed has an argument that is not part of its name.
	sha, pushed := strings.CutPrefix(name, "pushed ")
	if pushed {
		name = "pushed"
	}
	allows, ok := claimEvents[name]
	if !ok {
		return "", fmt.Errorf("%q is no event of a claimed task", name)
	}
	if err := allows(t); err != nil {
		return "", err
	}
	if len(req.Body) > maxEventText {
		return "", fmt.Errorf("the text of an event has at most %d bytes", maxEventText)
	}
	if name == "pushed" && !commitID.MatchString(sha) {
		return "", fmt.Errorf("%q is no commit. The event pushed needs 40 or 64 lower-case hex digits", sha)
	}
	t.Claim.Seq = seq
	err = e.applyEvent(t, name, sha, strings.TrimSpace(req.Body))
	var saved *savedError
	switch {
	case errors.As(err, &saved):
		e.logf("event %q of task %s applied, but: %v", name, t.ID, err)
		return "", &appliedError{err}
	case err != nil:
		return "", &retryError{err}
	}
	return "", nil
}

// endBlock forgets the open blocked report of agent, which an event of that agent answers. A block of another agent stays.
func endBlock(t *task.Task, agent string) {
	if t.Blocked.Agent == agent {
		t.Blocked = task.Block{}
	}
}

// applyEvent writes the files of an event, saves the task and then tells the lead.
// Only done counts a round, and no event escalates at a limit of rounds, because the program applies its own.
func (e *Engine) applyEvent(t task.Task, name, sha, text string) error {
	var err error
	switch name {
	case "pushed":
		return e.applyPushed(t, sha, text)
	case "blocked worker":
		return e.block(t, e.workerOf(t), text)
	case "blocked reviewer":
		return e.block(t, e.reviewerOf(t), text)
	case "escalated":
		return e.escalateTask(t, text, true)
	case "progress":
		t.Progress = text
		keepNote(&t, text)
		endBlock(&t, e.workerOf(t))
	case "done":
		_, err = e.st.AddResult(t.ID, "worker", text)
		keepNote(&t, text)
		endBlock(&t, e.workerOf(t))
		t.StartReview()
	case "check-failed":
		_, err = e.st.AddResult(t.ID, "check", text)
		t.Blocked = task.Block{}
		t.FailReview()
	case "verdict pass":
		err = e.st.AddVerdict(t.ID, t.Round, true, text)
		endBlock(&t, e.reviewerOf(t))
		// A task with no repo has nothing to push, so the pass approves it.
		if t.Repo == "" && err == nil {
			t.Pending = nil
			return e.approve(t, landPosition, false)
		}
		t.AwaitPush()
	case "verdict fail":
		err = e.st.AddVerdict(t.ID, t.Round, false, text)
		endBlock(&t, e.reviewerOf(t))
		t.FailReview()
	}
	if err != nil {
		return err
	}
	t.MoveTo(t.StatePosition())
	return e.save(t)
}

// landPosition is where the default process waits for the lead, and only that process takes claims.
var landPosition = process.Position{List: "land", Agent: "integrate"}

// applyPushed brings the commit that the program pushed into the local task branch, and approves the task.
func (e *Engine) applyPushed(t task.Task, sha, text string) error {
	if err := e.fetchPushed(t, sha); err != nil {
		e.logf("event \"pushed\" of task %s failed: %v", t.ID, err)
		return fmt.Errorf("task %s: %w", t.ID, err)
	}
	if _, err := e.st.AddResult(t.ID, "worker", text); err != nil {
		return err
	}
	if keepNote(&t, text) {
		t.Pushed = text
	}
	if t.Lease != "" {
		t.Lease = sha
	}
	t.Pending, t.Blocked = nil, task.Block{}
	return e.approve(t, landPosition, true)
}

// fetchPushed asks the recorded push URL for the tip of the task branch, and fetches it only when it is sha.
func (e *Engine) fetchPushed(t task.Task, sha string) error {
	tip, err := e.w.ConfirmRemote(t, t.PushURL)
	if err != nil {
		return err
	}
	if tip != sha {
		return fmt.Errorf("branch %s is at %q on the push URL, not at %s", t.Branch, tip, sha)
	}
	// The remote held the lease and the program started from it, so a local branch there has no work of its own.
	return e.w.FetchBranch(t, sha, t.Lease)
}

// claimed returns the claimed task of a session name, and false for any other name.
func (e *Engine) claimed(name string) (task.Task, bool) {
	id, ok := e.sess.proc.ParseSession(name)
	if !ok {
		return task.Task{}, false
	}
	t, err := e.st.Task(id.Task)
	return t, err == nil && t.Claim.Ref != ""
}

// claimReply writes a reply on the claimed task t for its program.
func (e *Engine) claimReply(t task.Task, r drop.Reply) error {
	r.Re, r.Task = t.Claim.Ref, t.ID
	return e.writeReply(drop.ClaimSender, r)
}

// toClaim writes a message for a session of a claimed task as a reply to its program, and reports false for any other receiver.
func (e *Engine) toClaim(to, from, body string) (bool, error) {
	t, ok := e.claimed(to)
	if !ok {
		return false, nil
	}
	return true, e.claimReply(t, drop.Reply{From: from, Kind: drop.ReplyMessage, Agent: to, Body: body})
}

// claimFeedback keeps feedback on a claimed task for a local worker and writes it to the program.
// Feedback ends a review, its push wait and an escalation, because the program changes the result.
func (e *Engine) claimFeedback(t task.Task, from, body string) error {
	t.Pending = append(t.Pending, body)
	if t.State == task.Review || t.State == task.Escalated {
		t.ReworkClaim()
		t.MoveTo(t.StatePosition())
	}
	if err := e.save(t); err != nil {
		return err
	}
	return e.claimReply(t, drop.Reply{From: from, Kind: drop.ReplyFeedback, Body: body})
}

// refuseClaimed fails for a claimed task, for a command that would change what its program works on.
func refuseClaimed(t task.Task) error {
	if t.Claim.Ref == "" {
		return nil
	}
	return fmt.Errorf("task %s is claimed. To run this command, first run sfy claim return %s %s", t.ID, t.ID, t.Claim.Ref)
}
