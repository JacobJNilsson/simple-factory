package workspace_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/task"
	"github.com/JacobJNilsson/simple-factory/internal/workspace"
)

// remoteRepo returns a local repo whose origin holds the default branch and the branch chore/pr.
func remoteRepo(t *testing.T) (repo, remote string) {
	t.Helper()
	gitEnv(t)
	repo = newRepo(t)
	remote = t.TempDir()
	git(t, remote, "init", "--bare")
	git(t, repo, "remote", "add", "origin", remote)
	base := git(t, repo, "rev-parse", "--abbrev-ref", "HEAD")
	git(t, repo, "push", "origin", base)
	git(t, remote, "symbolic-ref", "HEAD", "refs/heads/"+base)
	git(t, repo, "checkout", "-b", "chore/pr")
	commitFile(t, repo, "pr.txt", "from the pr")
	git(t, repo, "push", "origin", "chore/pr")
	git(t, repo, "checkout", base)
	git(t, repo, "branch", "-D", "chore/pr")
	return repo, remote
}

func existingTask(repo, branch string) task.Task {
	return task.Task{ID: "t1", Title: "Rebase", Repo: repo, Existing: branch, Branch: branch}
}

func TestRemoteBranchReturnsTheShaOfTheRemoteBranch(t *testing.T) {
	repo, remote := remoteRepo(t)

	got, err := workspace.New(t.TempDir()).RemoteBranch(existingTask(repo, "chore/pr"))

	if want := git(t, remote, "rev-parse", "chore/pr"); err != nil || got != want {
		t.Fatalf("RemoteBranch() = %q, %v, want %q", got, err, want)
	}
}

func TestRemoteBranchRefusesTheDefaultBranch(t *testing.T) {
	repo, _ := remoteRepo(t)
	base := git(t, repo, "rev-parse", "--abbrev-ref", "HEAD")

	_, err := workspace.New(t.TempDir()).RemoteBranch(existingTask(repo, base))

	var refused *workspace.BranchError
	if !errors.As(err, &refused) {
		t.Fatalf("err = %v", err)
	}
}

func TestRemoteBranchRefusesABranchTheRemoteLacks(t *testing.T) {
	repo, _ := remoteRepo(t)

	_, err := workspace.New(t.TempDir()).RemoteBranch(existingTask(repo, "chore/missing"))

	var refused *workspace.BranchError
	if !errors.As(err, &refused) {
		t.Fatalf("err = %v", err)
	}
}

func TestRemoteBranchRefusesARepoWithoutOrigin(t *testing.T) {
	gitEnv(t)
	repo := newRepo(t)

	_, err := workspace.New(t.TempDir()).RemoteBranch(existingTask(repo, "chore/pr"))

	var refused *workspace.BranchError
	if !errors.As(err, &refused) {
		t.Fatalf("err = %v", err)
	}
}

func TestCreateChecksOutTheExistingBranchAtOriginWithoutUpstream(t *testing.T) {
	repo, remote := remoteRepo(t)

	dir, err := create(workspace.New(t.TempDir()), existingTask(repo, "chore/pr"))

	if err != nil {
		t.Fatal(err)
	}
	if got := git(t, dir, "rev-parse", "--abbrev-ref", "HEAD"); got != "chore/pr" {
		t.Errorf("branch = %s", got)
	}
	if got := git(t, dir, "for-each-ref", "--format=%(upstream)", "refs/heads/chore/pr"); got != "" {
		t.Errorf("upstream = %s, want none", got)
	}
	if got, want := git(t, dir, "rev-parse", "HEAD"), git(t, remote, "rev-parse", "chore/pr"); got != want {
		t.Errorf("HEAD = %s, want %s", got, want)
	}
}

// git refuses every write to a repo's config while .git/config.lock exists, and a sandbox of another session may hold that file.
func TestCreateChecksOutAnExistingBranchWhileTheConfigIsLocked(t *testing.T) {
	tests := []struct {
		name     string
		leftover bool
		reopened bool
		want     string
	}{
		{name: "no local branch", want: "origin/chore/pr"},
		{name: "leftover branch behind origin", leftover: true, want: "origin/chore/pr"},
		{name: "kept branch", leftover: true, reopened: true, want: "HEAD"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo, _ := remoteRepo(t)
			if tc.leftover {
				git(t, repo, "branch", "chore/pr", "HEAD")
			}
			if err := os.WriteFile(filepath.Join(repo, ".git", "config.lock"), nil, 0o444); err != nil {
				t.Fatal(err)
			}
			tk := existingTask(repo, "chore/pr")
			tk.Reopened = tc.reopened

			dir, err := create(workspace.New(t.TempDir()), tk)

			if err != nil {
				t.Fatal(err)
			}
			if got, want := git(t, dir, "rev-parse", "HEAD"), git(t, repo, "rev-parse", tc.want); got != want {
				t.Errorf("HEAD = %s, want %s", got, want)
			}
		})
	}
}

func TestTheExistingBranchTakesAForcePushWithLease(t *testing.T) {
	repo, remote := remoteRepo(t)
	dir, err := create(workspace.New(t.TempDir()), existingTask(repo, "chore/pr"))
	if err != nil {
		t.Fatal(err)
	}
	git(t, dir, "commit", "--amend", "-m", "rewritten")

	git(t, dir, "fetch", "origin")
	git(t, dir, "push", "--force-with-lease", "origin", "chore/pr")

	if got, want := git(t, remote, "rev-parse", "chore/pr"), git(t, dir, "rev-parse", "HEAD"); got != want {
		t.Errorf("remote branch = %s, want %s", got, want)
	}
}
