package engine_test

// sfy records a task's push URL at its first start and keeps it after later starts, edits and changes of origin.

import (
	"errors"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/task"
)

const recordedURL = "/srv/git/first.git"

// seedRepoTask stores task t1 with a repo in state, with branch feat/x once it has started, and with the push URL url.
func (v env) seedRepoTask(t *testing.T, state task.State, url string) {
	t.Helper()
	tk := task.Task{ID: "t1", Title: "Title", Description: "Do it.", Goal: "Done.", Repo: "some/repo", State: state, Source: "lead", PushURL: url}
	if state != task.Queued {
		tk.Branch, tk.Dir = "feat/x", "/work/t1"
	}
	if err := v.st.Create(tk); err != nil {
		t.Fatal(err)
	}
}

func TestThePushURLStaysAfterAFailedStartAnEditAndAChangeOfOrigin(t *testing.T) {
	v := newEnv(t)
	v.ws.origin = recordedURL
	v.seedRepoTask(t, task.Queued, "")
	v.l.startErr = errors.New("no pane")
	_ = v.e.Tick()
	v.ws.origin = "/srv/git/changed.git"
	v.l.startErr = nil

	mustOK(t, v.run("lead", "", "task edit", taskFile+"\n## Repo\n\nsome/repo\n", "t1"))
	v.tick(t)

	if tk := v.state(t, "t1"); tk.State != task.Working || tk.PushURL != recordedURL {
		t.Fatalf("got state %s, push URL %q", tk.State, tk.PushURL)
	}
}
