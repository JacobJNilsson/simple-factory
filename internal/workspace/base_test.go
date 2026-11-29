package workspace_test

// A task on a local repo with origin starts from origin's default branch after a fetch.
// Without origin, or when the fetch fails, it starts from the repo's HEAD, and the sfy log holds one warning line.

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/task"
	"github.com/JacobJNilsson/simple-factory/internal/workspace"
)

// aheadOrigin returns a local repo and the tip of origin's default branch, which the local default branch lacks.
// The local branch holds a commit that origin lacks, so a task that starts from HEAD does not start at the tip.
// With clone, the repo is a clone and has origin/HEAD. Without it, origin/HEAD is unset.
func aheadOrigin(t *testing.T, clone bool) (repo, tip string) {
	t.Helper()
	repo, remote := remoteRepo(t)
	if clone {
		repo = t.TempDir()
		git(t, repo, "clone", remote, ".")
	}
	other := t.TempDir()
	git(t, other, "clone", remote, ".")
	commitFile(t, other, "merged.txt", "merged on the remote")
	git(t, other, "push", "origin", "HEAD")
	commitFile(t, repo, "local.txt", "never pushed")
	return repo, git(t, other, "rev-parse", "HEAD")
}

func TestCreateStartsALocalRepoWithOriginAtOriginsDefaultBranch(t *testing.T) {
	for _, tc := range []struct {
		name  string
		clone bool
	}{
		{name: "origin/HEAD set", clone: true},
		{name: "origin/HEAD unset", clone: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, tip := aheadOrigin(t, tc.clone)
			ws := workspace.New(t.TempDir())
			var log bytes.Buffer
			ws.SetLog(&log)

			dir, err := create(ws, task.Task{ID: "t1", Repo: repo})

			if err != nil {
				t.Fatal(err)
			}
			if got := git(t, dir, "rev-parse", "HEAD"); got != tip {
				t.Fatalf("branch at %s, want origin's tip %s", got, tip)
			}
			if log.Len() != 0 {
				t.Fatalf("log = %q, want nothing", log.String())
			}
		})
	}
}

func TestCreateStartsALocalRepoAtHEADAndWarnsWhenOriginFails(t *testing.T) {
	for _, tc := range []struct {
		name   string
		origin string
		reason string
	}{
		{name: "no origin", origin: "", reason: "no remote named origin"},
		{name: "failing fetch", origin: "missing", reason: "git fetch origin"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gitEnv(t)
			repo := newRepo(t)
			if tc.origin != "" {
				git(t, repo, "remote", "add", "origin", filepath.Join(t.TempDir(), tc.origin))
			}
			ws := workspace.New(t.TempDir())
			var log bytes.Buffer
			ws.SetLog(&log)

			dir, err := create(ws, task.Task{ID: "t1", Repo: repo})

			if err != nil {
				t.Fatal(err)
			}
			if got, want := git(t, dir, "rev-parse", "HEAD"), git(t, repo, "rev-parse", "HEAD"); got != want {
				t.Fatalf("branch at %s, want HEAD %s", got, want)
			}
			lines := strings.Split(strings.TrimSuffix(log.String(), "\n"), "\n")
			if len(lines) != 1 || !strings.Contains(lines[0], "warning") || !strings.Contains(lines[0], repo) || !strings.Contains(lines[0], tc.reason) {
				t.Fatalf("log = %q, want one warning that names %s and %q", log.String(), repo, tc.reason)
			}
		})
	}
}
