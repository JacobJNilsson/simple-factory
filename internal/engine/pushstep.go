package engine

import (
	"fmt"

	"github.com/JacobJNilsson/simple-factory/internal/process"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// pushRefusal returns why the worker of task t may not push now under process proc, or nil when it may.
func pushRefusal(proc process.Process, t task.Task) error {
	switch {
	case !t.Pushing || !atPushStep(proc, t):
		return fmt.Errorf("task %s waits for no push", t.ID)
	case t.HoldsPush():
		return fmt.Errorf("task %s holds its push until the operator releases it", t.ID)
	case !proc.Owner(t.Position().Agent).Permissions.Push:
		return fmt.Errorf("the agent %s of task %s has no push = true", t.Position().Agent, t.ID)
	}
	return nil
}

// atPushStep reports whether task t is at a claude agent of proc that ends when its worker reports the push.
func atPushStep(proc process.Process, t task.Task) bool {
	a := proc.Agents[t.Position().Agent]
	return a.Harness == process.Claude && a.Ends == process.EndsPushed
}

// noPushURLNote returns the reason of a task that escalates because it has no recorded push URL.
func noPushURLNote(id string) string {
	return fmt.Sprintf("Task %s has no recorded push URL. Ask the operator for the URL, run sfy task remote %s <url>, then run sfy task resume %s.", id, id, id)
}
