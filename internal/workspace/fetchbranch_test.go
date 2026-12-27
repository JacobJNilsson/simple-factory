package workspace_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/task"
	"github.com/JacobJNilsson/simple-factory/internal/workspace"
)

// pushElsewhere commits to branch in another clone of remote, pushes it and returns the new commit.
func pushElsewhere(t *testing.T, remote, branch string) string {
	t.Helper()
	work := t.TempDir()
	git(t, work, "clone", "-q", remote, ".")
	git(t, work, "checkout", "-q", branch)
	commitFile(t, work, "helper.txt", "from elsewhere")
	git(t, work, "push", "-q", "origin", branch)
	return git(t, work, "rev-parse", "HEAD")
}

// commitOn adds a commit to the local branch of repo and returns to the branch that was checked out.
func commitOn(t *testing.T, repo, branch string) {
	t.Helper()
	git(t, repo, "checkout", "-q", branch)
	commitFile(t, repo, "local.txt", "only here")
	git(t, repo, "checkout", "-q", "-")
}

// reserved reserves the branch of a new task in a repo with an origin, and pushes that branch.
func reserved(t *testing.T) (repo, remote string, tk task.Task) {
	t.Helper()
	repo, remote = originRepo(t)
	tk = repoTask(repo)
	p, err := workspace.New(t.TempDir()).Reserve(tk)
	if err != nil {
		t.Fatal(err)
	}
	tk.Branch, tk.PushURL = p.Branch, p.PushURL
	git(t, repo, "push", "-q", "origin", tk.Branch)
	return repo, remote, tk
}

func TestFetchBranchMovesTheLocalBranchToThePushedCommit(t *testing.T) {
	repo, remote, tk := reserved(t)
	sha := pushElsewhere(t, remote, tk.Branch)

	err := workspace.New(t.TempDir()).FetchBranch(tk, sha)

	if got := git(t, repo, "rev-parse", tk.Branch); err != nil || got != sha {
		t.Fatalf("FetchBranch() = %v, branch at %s, want %s", err, got, sha)
	}
}

func TestFetchBranchKeepsABranchThatAWorktreeHolds(t *testing.T) {
	repo, remote, tk := reserved(t)
	sha := pushElsewhere(t, remote, tk.Branch)
	git(t, repo, "worktree", "add", "-q", filepath.Join(t.TempDir(), "other"), tk.Branch)
	before := heads(t, repo)

	err := workspace.New(t.TempDir()).FetchBranch(tk, sha)

	var busy *workspace.BranchBusyError
	if after := heads(t, repo); !errors.As(err, &busy) || after != before {
		t.Fatalf("FetchBranch() = %v, want a BranchBusyError and no moved branch\nbefore:\n%s\nafter:\n%s", err, before, after)
	}
}

func TestFetchBranchKeepsALocalCommitThatThePushedCommitLacks(t *testing.T) {
	cases := map[string]func(t *testing.T) (repo, remote string, tk task.Task){
		"a Branch section": func(t *testing.T) (string, string, task.Task) {
			repo, remote := remoteRepo(t)
			tk := existingTask(repo, "chore/pr")
			tk.PushURL = remote
			if _, err := workspace.New(t.TempDir()).Reserve(tk); err != nil {
				t.Fatal(err)
			}
			git(t, repo, "branch", "chore/pr", "origin/chore/pr")
			return repo, remote, tk
		},
		"a new branch": reserved,
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			repo, remote, tk := setup(t)
			commitOn(t, repo, tk.Branch)
			sha := pushElsewhere(t, remote, tk.Branch)
			before := heads(t, repo)

			err := workspace.New(t.TempDir()).FetchBranch(tk, sha)

			var hasWork *workspace.BranchHasWorkError
			if after := heads(t, repo); !errors.As(err, &hasWork) || after != before {
				t.Fatalf("FetchBranch() = %v, want a BranchHasWorkError and no moved branch\nbefore:\n%s\nafter:\n%s", err, before, after)
			}
		})
	}
}
