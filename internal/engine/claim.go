package engine

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/JacobJNilsson/simple-factory/internal/process"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// claimRef limits a ref to the form of a drop's Id.
var claimRef = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// taken is what sfy claim take prints.
type taken struct {
	Branch   string   `json:"branch"`
	Existing bool     `json:"existing"`
	PushURL  string   `json:"push_url"`
	Feedback []string `json:"feedback"`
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
	p, err := e.w.Reserve(t)
	if err != nil {
		return "", fmt.Errorf("task %s: %w", t.ID, err)
	}
	t.Branch, t.Lease, t.PushURL = p.Branch, p.Lease, p.PushURL
	if t.PushURL == "" {
		// Reserve created the branch, so the record lets the task's local worker use it.
		return "", errors.Join(fmt.Errorf("task %s has no push URL, so no program can push its branch", t.ID), e.save(t))
	}
	t.TakeClaim(ref, first)
	if err := e.save(t); err != nil {
		return "", err
	}
	delete(e.startFails, t.ID)
	var out strings.Builder
	err = protocol.WriteJSON(&out, taken{Branch: t.Branch, Existing: t.Existing != "", PushURL: t.PushURL, Feedback: append([]string{}, t.Pending...)})
	return out.String(), err
}

// claimable returns why no program may claim the task, or nil.
func (e *Engine) claimable(t task.Task) error {
	// A reopened task has earlier work in its branch or workspace, which only this machine has.
	if t.Reopened {
		return fmt.Errorf("task %s is reopened, so it runs on this machine", t.ID)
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
	case t.Repo == "":
		return fmt.Errorf("task %s has no ## Repo section, so no program can claim it", t.ID)
	case t.Push == task.PushHold:
		return fmt.Errorf("task %s holds its push, so it runs on this machine", t.ID)
	case t.List != "" || !process.IsDefault(e.proc):
		return fmt.Errorf("task %s does not run the default process, so no program can claim it", t.ID)
	case t.Dir != "":
		return fmt.Errorf("task %s has a workspace, so it runs on this machine", t.ID)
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

// claimed returns the claimed task of a session name, and false for any other name.
func (e *Engine) claimed(name string) (task.Task, bool) {
	id, ok := e.sess.proc.ParseSession(name)
	if !ok {
		return task.Task{}, false
	}
	t, err := e.st.Task(id.Task)
	return t, err == nil && t.Claim.Ref != ""
}

// refuseClaimed fails for a claimed task, for a command that would change what its program works on.
func refuseClaimed(t task.Task) error {
	if t.Claim.Ref == "" {
		return nil
	}
	return fmt.Errorf("task %s is claimed. To run this command, first run sfy claim return %s %s", t.ID, t.ID, t.Claim.Ref)
}
