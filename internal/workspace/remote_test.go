package workspace_test

// ConfirmRemote asks the remote at a URL for the sha of the task's branch.

import (
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/workspace"
)

func TestConfirmRemoteReturnsTheShaOfTheTaskBranch(t *testing.T) {
	repo, remote := remoteRepo(t)

	got, err := workspace.New(t.TempDir()).ConfirmRemote(existingTask(repo, "chore/pr"), remote)

	if want := git(t, remote, "rev-parse", "chore/pr"); err != nil || got != want {
		t.Fatalf("ConfirmRemote() = %q, %v, want %q", got, err, want)
	}
}
