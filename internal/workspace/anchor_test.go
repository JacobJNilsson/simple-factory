package workspace_test

// sfy changes a repo's branches and worktrees through its own git folder, and the changes reach the repo itself.
// Remove refuses a worktree that does not belong to the task's recorded repo.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/task"
	"github.com/JacobJNilsson/simple-factory/internal/workspace"
)

func TestPrepareCreatesTheBranchInTheRepoAndChecksItOut(t *testing.T) {
	for _, c := range []struct {
		name string
		// linked makes the task's repo folder a linked worktree of the main checkout.
		linked bool
	}{
		{"main checkout", false},
		{"linked worktree", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			gitEnv(t)
			main := newRepo(t)
			repo := main
			if c.linked {
				repo = filepath.Join(t.TempDir(), "linked")
				git(t, main, "worktree", "add", "--detach", repo)
			}

			p, err := workspace.New(t.TempDir()).Prepare(task.Task{ID: "t1", Repo: repo, Branch: "fix/one"})

			if err != nil {
				t.Fatal(err)
			}
			if got, want := git(t, main, "rev-parse", "refs/heads/fix/one"), git(t, repo, "rev-parse", "HEAD"); got != want {
				t.Errorf("fix/one in the repo = %s, want %s", got, want)
			}
			if got := git(t, p.Dir, "symbolic-ref", "HEAD"); got != "refs/heads/fix/one" {
				t.Errorf("the worktree is on %s, want refs/heads/fix/one", got)
			}
		})
	}
}

func TestRemoveKeepsAWorktreeOfAnotherRepo(t *testing.T) {
	ws, tk, dir := newWorktree(t, "t1")
	tk.Repo = newRepo(t)

	err := ws.Remove(tk)

	if err == nil {
		t.Fatal("Remove succeeded for a worktree of another repo")
	}
	if _, err := os.Stat(filepath.Join(dir, "hello.txt")); err != nil {
		t.Errorf("the folder is gone: %v", err)
	}
}
