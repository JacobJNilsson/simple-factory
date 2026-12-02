package workspace_test

// Prepare records the push URL of the repo's origin once, at the first start of a task, and never replaces a record.

import (
	"path/filepath"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/task"
	"github.com/JacobJNilsson/simple-factory/internal/workspace"
)

func TestPrepareRecordsThePushURLOnlyAtTheFirstStart(t *testing.T) {
	tests := []struct {
		name string
		// setup changes the repo and the task, and returns the push URL that Prepare must return.
		setup func(t *testing.T, repo string, tk *task.Task) string
	}{
		{"local repo", func(t *testing.T, repo string, _ *task.Task) string {
			git(t, repo, "remote", "add", "origin", "/srv/git/project.git")
			return "/srv/git/project.git"
		}},
		{"URL repo", func(_ *testing.T, repo string, tk *task.Task) string {
			tk.Repo = "file://" + repo
			return "file://" + repo
		}},
		{"separate push URL", func(t *testing.T, repo string, _ *task.Task) string {
			git(t, repo, "remote", "add", "origin", "https://example.com/fetch.git")
			git(t, repo, "remote", "set-url", "--push", "origin", "git@example.com:push.git")
			return "git@example.com:push.git"
		}},
		{"relative path", func(t *testing.T, repo string, _ *task.Task) string {
			git(t, repo, "remote", "add", "origin", "../project.git")
			root, err := filepath.EvalSymlinks(repo)
			if err != nil {
				t.Fatal(err)
			}
			return filepath.Join(filepath.Dir(root), "project.git")
		}},
		{"no origin", func(*testing.T, string, *task.Task) string {
			return ""
		}},
		{"existing record", func(t *testing.T, repo string, tk *task.Task) string {
			git(t, repo, "remote", "add", "origin", "/srv/git/other.git")
			tk.PushURL = "/srv/git/project.git"
			return "/srv/git/project.git"
		}},
		{"reopened task without a record", func(t *testing.T, repo string, tk *task.Task) string {
			git(t, repo, "remote", "add", "origin", "/srv/git/project.git")
			tk.Reopened = true
			return ""
		}},
		{"running task without a record", func(t *testing.T, repo string, tk *task.Task) string {
			git(t, repo, "remote", "add", "origin", "/srv/git/project.git")
			tk.Dir = "/work/t1"
			return ""
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gitEnv(t)
			repo := newRepo(t)
			// A recorded branch keeps Prepare from asking a remote that the fixture does not create.
			tk := task.Task{ID: "t1", Repo: repo, Branch: "feat/record"}
			want := tt.setup(t, repo, &tk)

			p, err := workspace.New(t.TempDir()).Prepare(tk)

			if err != nil || p.PushURL != want {
				t.Errorf("PushURL = %q, %v, want %q", p.PushURL, err, want)
			}
		})
	}
}
