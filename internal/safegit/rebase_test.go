package safegit_test

// Rebase makes the rebased commits in a scratch repo and moves no ref of the repo. Update moves a worktree's index and files between two commits.
// Neither reads the repo's config or runs its hooks, and both leave sfy's own git folder empty.

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/safegit"
)

// rebaseRepo returns a factory folder, a Runner in it and a main checkout.
// Branch task adds task.txt to the first commit, and main then adds main.txt, so a rebase of task onto main has no conflict.
// The repo's hooks write a marker file, which the tests expect to stay absent.
func rebaseRepo(t *testing.T) (home string, r *safegit.Runner, main, marker string) {
	t.Helper()
	t.Setenv("HOME", tempDir(t))
	t.Setenv("XDG_CONFIG_HOME", tempDir(t))
	t.Setenv("GIT_COMMITTER_NAME", "sfy")
	t.Setenv("GIT_COMMITTER_EMAIL", "sfy@example.com")
	home = tempDir(t)
	main = newRepo(t)
	git(t, main, "checkout", "-q", "-b", "task")
	writeFile(t, filepath.Join(main, "task.txt"), "task\n", 0o600)
	git(t, main, "add", "task.txt")
	git(t, main, "commit", "-q", "-m", "task")
	git(t, main, "checkout", "-q", "main")
	writeFile(t, filepath.Join(main, "main.txt"), "main\n", 0o600)
	git(t, main, "add", "main.txt")
	git(t, main, "commit", "-q", "-m", "main")
	marker = filepath.Join(tempDir(t), "marker")
	for _, hook := range []string{"post-checkout", "post-rewrite", "post-merge"} {
		writeFile(t, filepath.Join(main, ".git", "hooks", hook), "#!/bin/sh\ntouch "+marker+"\n", 0o700)
	}
	return home, safegit.New(home), main, marker
}

// assertEmptyFolder fails the test when sfy's own git folder in home holds an entry.
func assertEmptyFolder(t *testing.T, home string) {
	t.Helper()
	if left, _ := os.ReadDir(safegit.Folder(home)); len(left) > 0 {
		t.Errorf("sfy's git folder holds %d entries, want none", len(left))
	}
}

func TestRebaseReturnsANewCommitOnTheBaseAndMovesNoRef(t *testing.T) {
	home, r, main, marker := rebaseRepo(t)
	tip, base := revParse(t, main, "refs/heads/task"), revParse(t, main, "refs/heads/main")

	got, err := r.Rebase(find(t, main), tip, base)
	if err != nil {
		t.Fatal(err)
	}

	if parent := revParse(t, main, got+"^"); parent != base {
		t.Errorf("the new commit's parent is %s, want %s", parent, base)
	}
	if now := revParse(t, main, "refs/heads/task"); now != tip {
		t.Errorf("refs/heads/task moved to %s", now)
	}
	if _, err := os.Lstat(marker); err == nil {
		t.Error("a hook of the repo ran")
	}
	assertEmptyFolder(t, home)
}

func TestRebaseReturnsTheTipWhenItIsOnTheBase(t *testing.T) {
	_, r, main, _ := rebaseRepo(t)
	git(t, main, "checkout", "-q", "task")
	git(t, main, "rebase", "-q", "main")
	tip, base := revParse(t, main, "refs/heads/task"), revParse(t, main, "refs/heads/main")

	got, err := r.Rebase(find(t, main), tip, base)

	if err != nil || got != tip {
		t.Errorf("Rebase = %s, %v, want %s, nil", got, err, tip)
	}
}

func TestRebaseStopsOnAConflictAndLeavesNoScratchRepo(t *testing.T) {
	home, r, main, _ := rebaseRepo(t)
	git(t, main, "checkout", "-q", "task")
	writeFile(t, filepath.Join(main, "main.txt"), "task\n", 0o600)
	git(t, main, "add", "main.txt")
	git(t, main, "commit", "-q", "-m", "task version")
	git(t, main, "checkout", "-q", "main")

	_, err := r.Rebase(find(t, main), revParse(t, main, "refs/heads/task"), revParse(t, main, "refs/heads/main"))

	if err == nil {
		t.Fatal("Rebase passed, want a conflict")
	}
	assertEmptyFolder(t, home)
}

func TestRebaseTakesNoIdentityFromTheReposConfig(t *testing.T) {
	_, r, main, _ := rebaseRepo(t)
	git(t, main, "config", "user.name", "repo-value")
	// The identity comes from the global config here, because a GIT_COMMITTER_ variable would hide the repo's value.
	for _, name := range []string{"GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"} {
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	global := filepath.Join(os.Getenv("HOME"), ".gitconfig")
	writeFile(t, global, "[user]\n\tname = sfy\n\temail = sfy@example.com\n", 0o600)
	// The machine that runs the test may name another global file.
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	tip, base := revParse(t, main, "refs/heads/task"), revParse(t, main, "refs/heads/main")

	got, err := r.Rebase(find(t, main), tip, base)
	if err != nil {
		t.Fatal(err)
	}

	name, err := r.Shared(find(t, main), safegit.Offline, "log", "-1", "--format=%cn", got)
	if err != nil || name != "sfy" {
		t.Errorf("committer = %q, %v, want sfy", name, err)
	}
}

// updateWorktree returns a Runner, a main checkout from rebaseRepo, and a worktree of it at the first commit, before main.txt.
func updateWorktree(t *testing.T) (home string, r *safegit.Runner, main, worktree string) {
	t.Helper()
	home, r, main, _ = rebaseRepo(t)
	worktree = addWorktree(t, main, "wt")
	git(t, worktree, "checkout", "-q", "--detach", "main^")
	return home, r, main, worktree
}

func TestUpdateMovesTheIndexAndTheFilesOfAWorktree(t *testing.T) {
	home, r, main, worktree := updateWorktree(t)
	from, to := revParse(t, main, "refs/heads/main^"), revParse(t, main, "refs/heads/main")

	if err := r.Update(find(t, main), worktree, from, to); err != nil {
		t.Fatal(err)
	}

	git(t, worktree, "update-ref", "--no-deref", "HEAD", to)
	if dirty, err := r.Status(find(t, main), worktree, to); err != nil || dirty {
		t.Errorf("Status after the update = %v, %v, want false, nil", dirty, err)
	}
	assertEmptyFolder(t, home)
}

func TestUpdateKeepsAConflictingLocalFile(t *testing.T) {
	_, r, main, worktree := updateWorktree(t)
	from, to := revParse(t, main, "refs/heads/main^"), revParse(t, main, "refs/heads/main")
	writeFile(t, filepath.Join(worktree, "main.txt"), "local\n", 0o600)

	err := r.Update(find(t, main), worktree, from, to)

	if err == nil {
		t.Fatal("Update passed, want an error")
	}
	if body, _ := os.ReadFile(filepath.Join(worktree, "main.txt")); string(body) != "local\n" {
		t.Errorf("main.txt holds %q, want the local file", body)
	}
}

func TestUpdateRefusesAWorktreeOfAnotherRepo(t *testing.T) {
	_, r, main, _ := rebaseRepo(t)
	other := newRepo(t)
	worktree := addWorktree(t, other, "wt")
	sha := revParse(t, main, "refs/heads/main")

	err := r.Update(find(t, main), worktree, sha, sha)

	if gitErr := (*safegit.GitFileError)(nil); !errors.As(err, &gitErr) {
		t.Errorf("Update = %v, want a *GitFileError", err)
	}
}
