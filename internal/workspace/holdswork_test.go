package workspace_test

// A repo task's worktree holds work unless it matches the tip of the task branch, with nothing untracked.
// A worktree whose git link does not belong to the task's repo counts as work, so sfy keeps the folder.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/task"
)

func TestHoldsWorkComparesTheWorktreeWithTheTaskBranch(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(t *testing.T, dir string, tk *task.Task)
		want   bool
	}{
		{"clean", func(*testing.T, string, *task.Task) {}, false},
		{"clean with a split index", func(t *testing.T, dir string, _ *task.Task) {
			git(t, dir, "update-index", "--split-index")
			if shared, _ := filepath.Glob(filepath.Join(git(t, dir, "rev-parse", "--absolute-git-dir"), "sharedindex.*")); len(shared) == 0 {
				t.Fatal("the fixture has no shared index file")
			}
		}, false},
		{"modified", func(t *testing.T, dir string, _ *task.Task) {
			writeTestFile(t, filepath.Join(dir, "hello.txt"), "changed")
		}, true},
		{"staged", func(t *testing.T, dir string, _ *task.Task) {
			writeTestFile(t, filepath.Join(dir, "new.txt"), "x")
			git(t, dir, "add", "new.txt")
		}, true},
		{"untracked", func(t *testing.T, dir string, _ *task.Task) {
			writeTestFile(t, filepath.Join(dir, "new.txt"), "x")
		}, true},
		{"deleted", func(t *testing.T, dir string, _ *task.Task) {
			if err := os.Remove(filepath.Join(dir, "hello.txt")); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"a commit outside the task branch", func(t *testing.T, dir string, _ *task.Task) {
			git(t, dir, "checkout", "-q", "--detach")
			writeTestFile(t, filepath.Join(dir, "hello.txt"), "changed")
			git(t, dir, "commit", "-q", "-am", "elsewhere")
		}, true},
		{"a missing branch", func(_ *testing.T, _ string, tk *task.Task) {
			tk.Branch = "sfy/missing"
		}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			ws, tk, dir := newWorktree(t, "t7")
			c.change(t, dir, &tk)

			held, err := ws.HoldsWork(tk)

			if err != nil || held != c.want {
				t.Errorf("HoldsWork = %v, %v, want %v, nil", held, err, c.want)
			}
		})
	}
}

func TestHoldsWorkKeepsAWorktreeWhoseGitLinkDoesNotMatch(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(t *testing.T, dir string)
	}{
		{"no git link in an empty folder", func(t *testing.T, dir string) {
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
					t.Fatal(err)
				}
			}
		}},
		{"a link to another repo", func(t *testing.T, dir string) {
			writeTestFile(t, filepath.Join(dir, ".git"), "gitdir: "+filepath.Join(newRepo(t), ".git")+"\n")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			ws, tk, dir := newWorktree(t, "t7")
			c.change(t, dir)

			held, err := ws.HoldsWork(tk)

			if err != nil || !held {
				t.Errorf("HoldsWork = %v, %v, want true, nil", held, err)
			}
		})
	}
}

// writeTestFile writes body to the file at path and fails the test on an error.
func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
