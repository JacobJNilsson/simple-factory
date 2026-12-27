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

func TestAdvanceBranchMovesTheBranchOnlyToACommitThatHoldsIt(t *testing.T) {
	repo, remote, tk := reserved(t)
	ws := workspace.New(t.TempDir())
	equal := git(t, repo, "rev-parse", tk.Branch)
	if err := ws.AdvanceBranch(tk, equal); err != nil {
		t.Fatalf("AdvanceBranch() to the local tip = %v", err)
	}
	sha := pushElsewhere(t, remote, tk.Branch)
	err := ws.AdvanceBranch(tk, sha)
	if got := git(t, repo, "rev-parse", tk.Branch); err != nil || got != sha {
		t.Fatalf("AdvanceBranch() = %v, branch at %s, want %s", err, got, sha)
	}

	commitOn(t, repo, tk.Branch)
	before := heads(t, repo)
	var hasWork *workspace.BranchHasWorkError
	err = ws.AdvanceBranch(tk, sha)
	if after := heads(t, repo); !errors.As(err, &hasWork) || after != before {
		t.Fatalf("AdvanceBranch() with a local commit = %v\nbefore:\n%s\nafter:\n%s", err, before, after)
	}
	other := filepath.Join(t.TempDir(), "other")
	git(t, repo, "worktree", "add", "-q", other, tk.Branch)
	var busy *workspace.BranchBusyError
	if err := ws.AdvanceBranch(tk, sha); !errors.As(err, &busy) {
		t.Fatalf("AdvanceBranch() of a checked out branch = %v", err)
	}
	git(t, repo, "worktree", "remove", other)
	git(t, repo, "branch", "-q", "-D", tk.Branch)
	if err := ws.AdvanceBranch(tk, sha); err == nil {
		t.Fatalf("AdvanceBranch() without a local branch = %v", err)
	}
}

func TestFetchBranchMovesTheLocalBranchToThePushedCommit(t *testing.T) {
	repo, remote, tk := reserved(t)
	sha := pushElsewhere(t, remote, tk.Branch)

	err := workspace.New(t.TempDir()).FetchBranch(tk, sha, "")

	if got := git(t, repo, "rev-parse", tk.Branch); err != nil || got != sha {
		t.Fatalf("FetchBranch() = %v, branch at %s, want %s", err, got, sha)
	}
}

func TestFetchBranchKeepsALocalBranchThatItMustNotMove(t *testing.T) {
	// Each case changes the local branch and returns the tip that the caller names as replaceable.
	cases := map[string]struct {
		setup func(t *testing.T, repo, branch string) (replace string)
		want  any
	}{
		"a commit beyond the lease": {func(t *testing.T, repo, branch string) string {
			lease := git(t, repo, "rev-parse", branch)
			commitOn(t, repo, branch)
			return lease
		}, new(*workspace.BranchHasWorkError)},
		"a commit and no lease": {func(t *testing.T, repo, branch string) string {
			commitOn(t, repo, branch)
			return ""
		}, new(*workspace.BranchHasWorkError)},
		"a worktree at the lease": {func(t *testing.T, repo, branch string) string {
			git(t, repo, "worktree", "add", "-q", filepath.Join(t.TempDir(), "other"), branch)
			return git(t, repo, "rev-parse", branch)
		}, new(*workspace.BranchBusyError)},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			repo, remote, tk := reserved(t)
			replace := c.setup(t, repo, tk.Branch)
			sha := pushElsewhere(t, remote, tk.Branch)
			before := heads(t, repo)

			err := workspace.New(t.TempDir()).FetchBranch(tk, sha, replace)

			if after := heads(t, repo); !errors.As(err, c.want) || after != before {
				t.Fatalf("FetchBranch() = %v, want a %T and no moved branch\nbefore:\n%s\nafter:\n%s", err, c.want, before, after)
			}
		})
	}
}
