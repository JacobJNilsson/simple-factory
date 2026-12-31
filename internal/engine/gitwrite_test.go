package engine_test

// The spec of a worker of a task with a repo names the git folders that a commit writes. No other spec names one.

import (
	"errors"
	"slices"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/task"
)

func TestTheWorkerOfARepoTaskGetsTheGitFoldersToWrite(t *testing.T) {
	v := newEnv(t)
	v.ws.gitWrite = []string{"/repo/.git/objects", "/repo/.git/refs"}

	v.firstReview(t)

	if len(v.l.started) != 2 {
		t.Fatalf("started %+v, want a worker and a reviewer", v.l.started)
	}
	worker, reviewer := v.l.started[0], v.l.started[1]
	if !slices.Equal(worker.GitWrite, v.ws.gitWrite) {
		t.Errorf("worker GitWrite = %q, want %q", worker.GitWrite, v.ws.gitWrite)
	}
	if len(reviewer.GitWrite) != 0 {
		t.Errorf("reviewer GitWrite = %q, want none", reviewer.GitWrite)
	}
}

func TestTheWorkerOfATaskWithoutRepoGetsNoGitFolder(t *testing.T) {
	v := newEnv(t)
	v.ws.gitWrite = []string{"/repo/.git/objects"}
	v.seed(t, task.Queued, 0)

	v.tick(t)

	if len(v.l.started) != 1 || len(v.l.started[0].GitWrite) != 0 {
		t.Fatalf("started %+v, want one worker with no GitWrite", v.l.started)
	}
}

func TestAWorkerStartsWithoutGitFoldersWhenItsGitCheckFails(t *testing.T) {
	v := newEnv(t)
	v.ws.gitWriteErr = errors.New("the git link does not match")
	v.seedRepo(t, task.Queued, 0)

	v.tick(t)

	if len(v.l.started) != 1 || len(v.l.started[0].GitWrite) != 0 {
		t.Fatalf("started %+v, want one worker with no GitWrite", v.l.started)
	}
}
