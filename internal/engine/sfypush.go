package engine

import (
	"errors"
	"fmt"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/safegit"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// push pushes the task branch for the worker that waits to push, and saves the pushed sha as the lease of the next push.
// A task without a push URL, or a workspace of another repo, escalates and keeps its push wait, so a resume returns to the push.
// Any other error leaves the task as it was.
func (e *Engine) push(req protocol.Request) (string, error) {
	t, err := e.worker(req, task.Review)
	if err != nil {
		return "", err
	}
	if err := e.refusePush(t); err != nil {
		return "", err
	}
	if t.PushURL == "" {
		why := noPushURLNote(t.ID)
		return "", errors.Join(errors.New(why), e.escalateTask(t, why, true))
	}
	sha, err := e.w.Push(t)
	if gitErr := (*safegit.GitFileError)(nil); errors.As(err, &gitErr) {
		e.logf("push task %s: %v", t.ID, err)
		why := mismatchNote(t.ID)
		return "", errors.Join(errors.New(why), e.escalateTask(t, why, true))
	}
	if err != nil {
		return "", err
	}
	t.Lease = sha
	if err := e.saveUnstamped(t); err != nil {
		return "", fmt.Errorf("sfy pushed %s but did not save it, so run sfy push again: %w", sha, err)
	}
	return fmt.Sprintf("Pushed %s at %s. Run sfy report pushed <summary>.", e.w.BranchOf(t), sha), nil
}

// refusePush returns why the worker of task t may not push now, or nil when it may.
func (e *Engine) refusePush(t task.Task) error {
	switch {
	case !t.Pushing || !e.atPushAgent(t):
		return fmt.Errorf("task %s waits for no push", t.ID)
	case t.HoldsPush():
		return fmt.Errorf("task %s holds its push until the operator releases it", t.ID)
	case !e.proc.Owner(t.Position().Agent).Permissions.Push:
		return fmt.Errorf("the agent %s of task %s has no push = true", t.Position().Agent, t.ID)
	}
	return nil
}

// noPushURLNote returns the reason of a task that escalates because it has no recorded push URL.
func noPushURLNote(id string) string {
	return fmt.Sprintf("Task %s has no recorded push URL. Ask the operator for the URL, run sfy task remote %s <url>, then run sfy task resume %s.", id, id, id)
}
