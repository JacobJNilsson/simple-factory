package workspace_test

// Helpers for the tests of the push command and of integration, which push a task branch to a bare remote.

import (
	"os"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/task"
	"github.com/JacobJNilsson/simple-factory/internal/workspace"
)

// pushTask returns a task whose branch sfy/t1 holds one commit more than the repo's default branch, and its worktree.
// The task's push URL is a new empty bare remote, which the tests read after the push.
func pushTask(t *testing.T) (ws *workspace.Workspaces, tk task.Task, dir string) {
	t.Helper()
	ws, tk, dir = newWorktree(t, "t1")
	commitFile(t, dir, "task.txt", "from the task")
	tk.PushURL = bareRemote(t)
	return ws, tk, dir
}

// bareRemote returns a new empty bare repo.
func bareRemote(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "--bare")
	return dir
}

// refs returns every ref of the repo at dir with its sha, one per line.
func refs(t *testing.T, dir string) string {
	t.Helper()
	return git(t, dir, "for-each-ref", "--format=%(refname) %(objectname)")
}

// writeHook writes an executable file at path.
func writeHook(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
}
