package engine

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// taskRemote records the push URL of a task after the remote at that URL answered for the task's branch.
// An empty lease takes the remote's sha. A recorded lease stays, so a confirmation accepts no remote change that sfy has not seen.
func (e *Engine) taskRemote(req protocol.Request) (string, error) {
	t, err := e.load(req)
	if err != nil {
		return "", err
	}
	if len(req.Args) != 2 {
		return "", errors.New("sfy task remote needs a task id and a URL")
	}
	branch := e.w.BranchOf(t)
	if err := refuseRemote(t, branch); err != nil {
		return "", err
	}
	pushURL := req.Args[1]
	sha, err := e.w.ConfirmRemote(t, pushURL)
	if err != nil {
		return "", err
	}
	t.PushURL = pushURL
	if t.Lease == "" {
		t.Lease = sha
	}
	if err := e.saveUnstamped(t); err != nil {
		return "", err
	}
	at := "The remote has no branch " + branch + " yet."
	if sha != "" {
		at = fmt.Sprintf("Branch %s is at %s on that remote.", branch, sha)
	}
	return fmt.Sprintf("Task %s pushes to %s. %s", t.ID, withoutLogin(pushURL), at), nil
}

// refuseRemote returns why sfy task remote refuses task t on branch, or nil when it accepts the task.
func refuseRemote(t task.Task, branch string) error {
	switch {
	case t.Repo == "":
		return fmt.Errorf("task %s has no repo, so it pushes nothing", t.ID)
	case t.State == task.Done || t.State == task.Cancelled:
		return fmt.Errorf("task %s is %s, so it pushes nothing", t.ID, t.State)
	case branch == "":
		return fmt.Errorf("task %s has no branch yet. sfy records its push URL when the task starts", t.ID)
	}
	return nil
}

// withoutLogin returns a URL with :// without its user and password, so that the output shows no login.
// A URL that does not parse gives a placeholder, and any other form stays as it is.
func withoutLogin(raw string) string {
	if !strings.Contains(raw, "://") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "the given URL"
	}
	u.User = nil
	return u.String()
}
