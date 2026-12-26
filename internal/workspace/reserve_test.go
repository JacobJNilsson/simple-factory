package workspace_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/task"
	"github.com/JacobJNilsson/simple-factory/internal/workspace"
)

// originRepo returns a local repo whose origin is a bare repo that holds the default branch and no other.
func originRepo(t *testing.T) (repo, remote string) {
	t.Helper()
	gitEnv(t)
	repo = newRepo(t)
	remote, base := withOrigin(t, repo)
	git(t, remote, "symbolic-ref", "HEAD", "refs/heads/"+base)
	return repo, remote
}

// heads lists the local branches alone, because a fetch may add refs such as origin/HEAD.
func heads(t *testing.T, dir string) string {
	t.Helper()
	return git(t, dir, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads")
}

func TestReserveCreatesTheBranchAtTheBaseAndMakesNoFolder(t *testing.T) {
	gitEnv(t)
	repo := newRepo(t)
	home := t.TempDir()
	ws := workspace.New(home)

	p, err := ws.Reserve(repoTask(repo))
	second, err2 := ws.Reserve(task.Task{ID: "t2", Title: "Add locations", Repo: repo})

	if err != nil || err2 != nil || p.Branch != "feat/add-locations" || second.Branch != "feat/add-locations-2" {
		t.Fatalf("Reserve() = %+v, %v then %+v, %v", p, err, second, err2)
	}
	if got, want := git(t, repo, "rev-parse", p.Branch), git(t, repo, "rev-parse", "HEAD"); got != want {
		t.Fatalf("branch at %s, want %s", got, want)
	}
	if _, err := os.Stat(filepath.Join(home, "work")); !os.IsNotExist(err) {
		t.Fatalf("Reserve made a folder: %v", err)
	}
}

func TestReserveFailsWhileAWorktreeHoldsTheBranch(t *testing.T) {
	repo, remote := originRepo(t)
	other := filepath.Join(t.TempDir(), "other")
	git(t, repo, "worktree", "add", "-b", "feat/held", other)
	before := heads(t, repo)
	tk := task.Task{ID: "t1", Repo: repo, Branch: "feat/held", PushURL: remote}
	ws := workspace.New(t.TempDir())

	_, err := ws.Reserve(tk)

	var busy *workspace.BranchBusyError
	if after := heads(t, repo); !errors.As(err, &busy) || busy.Branch != "feat/held" || after != before {
		t.Fatalf("Reserve() = %v, want a BranchBusyError and no moved branch\nbefore:\n%s\nafter:\n%s", err, before, after)
	}
	if err := os.RemoveAll(other); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Reserve(tk); err != nil {
		t.Fatalf("Reserve after the worktree folder is gone: %v", err)
	}
}

func TestReserveFailsWhenTheLocalBranchHoldsWorkTheRemoteLacks(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T) (repo string, tk task.Task)
	}{
		{"a Branch section whose remote branch lacks the commit", func(t *testing.T) (string, task.Task) {
			repo, remote := remoteRepo(t)
			base := git(t, repo, "rev-parse", "--abbrev-ref", "HEAD")
			git(t, repo, "checkout", "-b", "chore/pr")
			commitFile(t, repo, "local.txt", "only here")
			git(t, repo, "checkout", base)
			tk := existingTask(repo, "chore/pr")
			tk.PushURL = remote
			return repo, tk
		}},
		{"a recorded branch that the remote lacks", func(t *testing.T) (string, task.Task) {
			repo, remote := originRepo(t)
			base := git(t, repo, "rev-parse", "--abbrev-ref", "HEAD")
			git(t, repo, "checkout", "-b", "feat/own")
			commitFile(t, repo, "local.txt", "only here")
			git(t, repo, "checkout", base)
			return repo, task.Task{ID: "t1", Repo: repo, Branch: "feat/own", PushURL: remote}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			repo, tk := c.setup(t)
			before := heads(t, repo)
			_, err := workspace.New(t.TempDir()).Reserve(tk)

			var hasWork *workspace.BranchHasWorkError
			if after := heads(t, repo); !errors.As(err, &hasWork) || after != before {
				t.Fatalf("Reserve() = %v, want a BranchHasWorkError and no moved branch\nbefore:\n%s\nafter:\n%s", err, before, after)
			}
		})
	}
}

func TestReserveAcceptsLocalCommitsThatThePushURLBranchHolds(t *testing.T) {
	repo, origin := remoteRepo(t)
	git(t, repo, "branch", "chore/pr", "origin/chore/pr")
	url := t.TempDir()
	git(t, url, "clone", "-q", "--bare", origin, ".")
	work := t.TempDir()
	git(t, work, "clone", "-q", "--branch", "chore/pr", url, ".")
	commitFile(t, work, "newer.txt", "unseen by the repo")
	git(t, work, "push", "-q", "origin", "chore/pr")
	tk := existingTask(repo, "chore/pr")
	tk.PushURL = url
	before := heads(t, repo)

	_, err := workspace.New(t.TempDir()).Reserve(tk)

	if after := heads(t, repo); err != nil || after != before {
		t.Fatalf("Reserve() = %v, want no error and no moved branch\nbefore:\n%s\nafter:\n%s", err, before, after)
	}
}

func TestReserveFailsWhenThePushURLDoesNotAnswer(t *testing.T) {
	repo, _ := originRepo(t)
	git(t, repo, "branch", "feat/own")
	tk := task.Task{ID: "t1", Repo: repo, Branch: "feat/own", PushURL: filepath.Join(t.TempDir(), "missing")}

	_, err := workspace.New(t.TempDir()).Reserve(tk)

	if err == nil {
		t.Fatal("Reserve() = nil, want the error of the push URL")
	}
}

func TestReserveCreatesNoBranchForABranchSection(t *testing.T) {
	repo, remote := remoteRepo(t)
	tk := existingTask(repo, "chore/pr")
	tk.PushURL = remote
	before := heads(t, repo)

	_, err := workspace.New(t.TempDir()).Reserve(tk)

	if after := heads(t, repo); err != nil || after != before {
		t.Fatalf("Reserve() = %v, want no error and no new branch\nbefore:\n%s\nafter:\n%s", err, before, after)
	}
}

func TestReserveAcceptsTheBranchItCreatedBefore(t *testing.T) {
	repo, _ := originRepo(t)
	ws := workspace.New(t.TempDir())
	first, err := ws.Reserve(repoTask(repo))
	if err != nil {
		t.Fatal(err)
	}
	tk := repoTask(repo)
	tk.Branch, tk.PushURL = first.Branch, first.PushURL

	again, err := ws.Reserve(tk)

	if err != nil || again.Branch != first.Branch {
		t.Fatalf("Reserve() = %+v, %v, want the branch %s again", again, err, first.Branch)
	}
}
