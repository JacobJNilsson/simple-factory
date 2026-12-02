package workspace_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/safegit"
	"github.com/JacobJNilsson/simple-factory/internal/task"
	"github.com/JacobJNilsson/simple-factory/internal/workspace"
)

// commitFile writes a file in dir and commits it.
func commitFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-m", "change "+name)
}

func TestIntegrateRebasesAndFastForwardsTheDefaultBranch(t *testing.T) {
	ws, tk, dir := newWorktree(t, "t1")
	repo := tk.Repo
	commitFile(t, dir, "task.txt", "from the task")
	commitFile(t, repo, "other.txt", "from main")

	if err := ws.Integrate(tk); err != nil {
		t.Fatal(err)
	}

	if got, want := git(t, repo, "rev-parse", "HEAD"), git(t, dir, "rev-parse", "HEAD"); got != want {
		t.Errorf("default branch %s, task branch %s", got, want)
	}
	if got := git(t, repo, "rev-list", "--merges", "--count", "HEAD"); got != "0" {
		t.Errorf("history has %s merge commits", got)
	}
	if got := git(t, repo, "rev-list", "--count", "HEAD"); got != "3" {
		t.Errorf("history has %s commits, want 3", got)
	}
	// The task's worktree follows its branch, so it is clean and holds the default branch's new file.
	if got := git(t, dir, "status", "--porcelain"); got != "" {
		t.Errorf("worktree status = %q, want clean", got)
	}
	if got := git(t, dir, "rev-parse", "--abbrev-ref", "HEAD"); got != "sfy/t1" {
		t.Errorf("worktree is on %s, want sfy/t1", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "other.txt")); err != nil {
		t.Errorf("worktree lacks other.txt: %v", err)
	}
}

// shas returns the shas of the default branch and the task branch sfy/t1 in repo.
func shas(t *testing.T, repo string) [2]string {
	t.Helper()
	return [2]string{git(t, repo, "rev-parse", "HEAD"), git(t, repo, "rev-parse", "refs/heads/sfy/t1")}
}

func TestIntegrateStopsBeforeABranchMovesWhenTheWorktreeHoldsWork(t *testing.T) {
	for _, name := range []string{"task.txt", "new.txt"} {
		t.Run(name, func(t *testing.T) {
			ws, tk, dir := newWorktree(t, "t1")
			commitFile(t, dir, "task.txt", "from the task")
			commitFile(t, tk.Repo, "other.txt", "from main")
			before := shas(t, tk.Repo)
			writeTestFile(t, filepath.Join(dir, name), "local")

			err := ws.Integrate(tk)

			var stopped *workspace.IntegrateError
			if !errors.As(err, &stopped) || stopped.Step != "check for uncommitted work" {
				t.Fatalf("err = %v, want a stop at the check for uncommitted work", err)
			}
			if after := shas(t, tk.Repo); after != before {
				t.Errorf("branches moved from %v to %v", before, after)
			}
			if body, _ := os.ReadFile(filepath.Join(dir, name)); string(body) != "local" {
				t.Errorf("%s holds %q, want the local file", name, body)
			}
		})
	}
}

func TestIntegrateMovesNothingWhenTheGitLinkDoesNotMatch(t *testing.T) {
	ws, tk, dir := newWorktree(t, "t1")
	commitFile(t, dir, "task.txt", "from the task")
	before := shas(t, tk.Repo)
	other := newRepo(t)
	git(t, other, "worktree", "add", "-q", "--detach", filepath.Join(t.TempDir(), "wt"))
	writeTestFile(t, filepath.Join(dir, ".git"), "gitdir: "+filepath.Join(other, ".git", "worktrees", "wt")+"\n")

	err := ws.Integrate(tk)

	if gitErr := (*safegit.GitFileError)(nil); !errors.As(err, &gitErr) {
		t.Fatalf("err = %v, want a *GitFileError", err)
	}
	if after := shas(t, tk.Repo); after != before {
		t.Errorf("branches moved from %v to %v", before, after)
	}
}

func TestIntegrateMovesTheTaskBranchBackWhenTheWorktreeUpdateFails(t *testing.T) {
	ws, tk, dir := newWorktree(t, "t1")
	commitFile(t, dir, "task.txt", "from the task")
	commitFile(t, tk.Repo, "other.txt", "from main")
	// A held index lock leaves the status clean, but the update cannot write the worktree's index.
	writeTestFile(t, filepath.Join(git(t, dir, "rev-parse", "--absolute-git-dir"), "index.lock"), "")
	before := shas(t, tk.Repo)

	err := ws.Integrate(tk)

	var stopped *workspace.IntegrateError
	if !errors.As(err, &stopped) || stopped.Step != "update the task worktree" {
		t.Fatalf("err = %v, want a failed update of the task worktree", err)
	}
	if after := shas(t, tk.Repo); after != before {
		t.Errorf("branches moved from %v to %v", before, after)
	}
}

func TestIntegrateRunsNoHookOfTheRepo(t *testing.T) {
	ws, tk, dir := newWorktree(t, "t1")
	commitFile(t, dir, "task.txt", "from the task")
	commitFile(t, tk.Repo, "other.txt", "from main")
	marker := filepath.Join(t.TempDir(), "marker")
	for _, hook := range []string{"post-checkout", "post-rewrite", "post-merge"} {
		path := filepath.Join(tk.Repo, ".git", "hooks", hook)
		if err := os.WriteFile(path, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	if err := ws.Integrate(tk); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Lstat(marker); err == nil {
		t.Error("a hook of the repo ran")
	}
}

func TestIntegrateWorksAfterTheWorkspaceIsRemoved(t *testing.T) {
	ws, tk, dir := newWorktree(t, "t1")
	commitFile(t, dir, "task.txt", "from the task")
	commitFile(t, tk.Repo, "other.txt", "from main")
	if err := ws.Remove(tk); err != nil {
		t.Fatal(err)
	}

	if err := ws.Integrate(tk); err != nil {
		t.Fatal(err)
	}

	if got := shas(t, tk.Repo); got[0] != got[1] {
		t.Errorf("default branch %s, task branch %s", got[0], got[1])
	}
}

func TestIntegrateStopsOnAConflictAndLeavesBothBranchesAsTheyWere(t *testing.T) {
	ws, tk, dir := newWorktree(t, "t1")
	repo := tk.Repo
	commitFile(t, dir, "hello.txt", "task version")
	commitFile(t, repo, "hello.txt", "main version")
	mainHead := git(t, repo, "rev-parse", "HEAD")
	taskHead := git(t, dir, "rev-parse", "HEAD")

	err := ws.Integrate(tk)

	var stopped *workspace.IntegrateError
	if !errors.As(err, &stopped) {
		t.Fatalf("err = %v", err)
	}
	if got := git(t, repo, "rev-parse", "HEAD"); got != mainHead {
		t.Errorf("default branch moved to %s", got)
	}
	if got := git(t, dir, "rev-parse", "HEAD"); got != taskHead {
		t.Errorf("task branch moved to %s", got)
	}
	if got := git(t, dir, "rev-parse", "--abbrev-ref", "HEAD"); got != "sfy/t1" {
		t.Errorf("worktree is on %s, so a rebase still runs", got)
	}
}

func TestIntegratePushesTheDefaultBranchWhenTheRepoHasARemote(t *testing.T) {
	ws, tk, dir := newWorktree(t, "t1")
	repo := tk.Repo
	remote := t.TempDir()
	git(t, remote, "init", "--bare")
	git(t, repo, "remote", "add", "origin", remote)
	branch := git(t, repo, "rev-parse", "--abbrev-ref", "HEAD")
	git(t, repo, "push", "origin", branch)
	commitFile(t, dir, "task.txt", "from the task")

	if err := ws.Integrate(tk); err != nil {
		t.Fatal(err)
	}

	if got, want := git(t, remote, "rev-parse", branch), git(t, repo, "rev-parse", "HEAD"); got != want {
		t.Errorf("remote has %s, want %s", got, want)
	}
}

func TestIntegrateStopsWhenTheRepoFolderHasAnotherBranchCheckedOut(t *testing.T) {
	ws, tk, dir := newWorktree(t, "t1")
	repo := tk.Repo
	remote := t.TempDir()
	git(t, remote, "init", "--bare")
	git(t, repo, "remote", "add", "origin", remote)
	base := git(t, repo, "rev-parse", "--abbrev-ref", "HEAD")
	git(t, repo, "push", "origin", base)
	git(t, repo, "remote", "set-head", "origin", base)
	git(t, repo, "checkout", "-b", "side")
	commitFile(t, dir, "task.txt", "from the task")

	err := ws.Integrate(task.Task{ID: "t1", Repo: repo})

	var stopped *workspace.IntegrateError
	if !errors.As(err, &stopped) {
		t.Fatalf("err = %v", err)
	}
}
