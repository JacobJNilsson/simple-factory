package safegit_test

// Shared and Merge read the repo's shared config and refs from the folders that Find gave.
// A config.worktree or commondir file in the repo's git folder changes neither, and Merge runs no hook of the repo.

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/safegit"
)

// runner returns a Runner in a new factory folder, with a home folder that holds no git config.
func runner(t *testing.T) *safegit.Runner {
	t.Helper()
	t.Setenv("HOME", tempDir(t))
	t.Setenv("XDG_CONFIG_HOME", tempDir(t))
	return safegit.New(tempDir(t))
}

// find returns the repo of folder and fails the test on an error.
func find(t *testing.T, folder string) safegit.Repo {
	t.Helper()
	repo, err := safegit.Find(folder)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

// writeFile writes body to the file at path and fails the test on an error.
func writeFile(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func TestSharedReadsNoValueFromTheReposConfigWorktree(t *testing.T) {
	r := runner(t)
	main := newRepo(t)
	git(t, main, "config", "extensions.worktreeConfig", "true")
	git(t, main, "config", "--worktree", "sfy.probe", "worktree")

	got, err := r.Shared(find(t, main), safegit.Offline, "config", "--get", "sfy.probe")

	if err == nil {
		t.Fatalf("sfy.probe = %q, want no value", got)
	}
}

func TestSharedIgnoresACommondirFileInTheGitFolder(t *testing.T) {
	r := runner(t)
	main := newRepo(t)
	git(t, main, "config", "sfy.probe", "shared")
	want, err := r.Shared(find(t, main), safegit.Offline, "rev-parse", "refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	other := tempDir(t)
	git(t, other, "init", "-q")
	writeFile(t, filepath.Join(main, ".git", "commondir"), other+"\n", 0o600)
	repo := find(t, main)

	sha, err := r.Shared(repo, safegit.Offline, "rev-parse", "refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	value, err := r.Shared(repo, safegit.Offline, "config", "--get", "sfy.probe")
	if err != nil {
		t.Fatal(err)
	}

	if sha != want || value != "shared" {
		t.Errorf("refs/heads/main = %s and sfy.probe = %q, want %s and shared", sha, value, want)
	}
}

// mergeRepo returns a main checkout on main and the sha of branch next, which adds next.txt one commit ahead of main.
func mergeRepo(t *testing.T) (main, next string) {
	t.Helper()
	main = newRepo(t)
	git(t, main, "checkout", "-q", "-b", "next")
	writeFile(t, filepath.Join(main, "next.txt"), "next\n", 0o600)
	git(t, main, "add", "next.txt")
	git(t, main, "commit", "-q", "-m", "next")
	git(t, main, "checkout", "-q", "main")
	return main, revParse(t, main, "refs/heads/next")
}

// revParse returns the sha of ref in the repo at dir.
func revParse(t *testing.T, dir, ref string) string {
	t.Helper()
	out, err := safegit.New(tempDir(t)).Shared(find(t, dir), safegit.Offline, "rev-parse", ref)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMergeMovesTheBranchTheIndexAndTheFiles(t *testing.T) {
	r := runner(t)
	main, next := mergeRepo(t)
	marker := filepath.Join(tempDir(t), "marker")
	writeFile(t, filepath.Join(main, ".git", "hooks", "post-merge"), "#!/bin/sh\ntouch "+marker+"\n", 0o700)

	if err := r.Merge(find(t, main), next); err != nil {
		t.Fatal(err)
	}

	if got := revParse(t, main, "refs/heads/main"); got != next {
		t.Errorf("main = %s, want %s", got, next)
	}
	// The index and the files match the new commit. The git helper fails the test on any difference.
	git(t, main, "diff", "--cached", "--quiet", "HEAD")
	git(t, main, "diff", "--quiet")
	if _, err := os.Stat(filepath.Join(main, "next.txt")); err != nil {
		t.Errorf("next.txt: %v", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the repo's post-merge hook ran")
	}
}

func TestMergeRefusesAndLeavesTheBranch(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(t *testing.T, main string)
	}{
		{"not a fast-forward", func(t *testing.T, main string) {
			git(t, main, "commit", "-q", "--allow-empty", "-m", "elsewhere")
		}},
		{"a local change", func(t *testing.T, main string) {
			writeFile(t, filepath.Join(main, "next.txt"), "local\n", 0o600)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := runner(t)
			main, next := mergeRepo(t)
			c.setup(t, main)
			before := revParse(t, main, "refs/heads/main")

			err := r.Merge(find(t, main), next)

			if err == nil {
				t.Fatal("Merge succeeded")
			}
			if got := revParse(t, main, "refs/heads/main"); got != before {
				t.Errorf("main = %s, want %s", got, before)
			}
		})
	}
}

func TestSharedAndMergeRefuseARepoWithReftable(t *testing.T) {
	r := runner(t)
	main := newRepo(t)
	if err := os.Mkdir(filepath.Join(main, ".git", "reftable"), 0o700); err != nil {
		t.Fatal(err)
	}
	repo := find(t, main)

	_, sharedErr := r.Shared(repo, safegit.Offline, "rev-parse", "HEAD")
	mergeErr := r.Merge(repo, "HEAD")

	if !errors.Is(sharedErr, safegit.ErrReftable) || !errors.Is(mergeErr, safegit.ErrReftable) {
		t.Errorf("Shared = %v and Merge = %v, want ErrReftable", sharedErr, mergeErr)
	}
}

func TestRunInWorktreeRefusesASubcommandOtherThanRebase(t *testing.T) {
	r := runner(t)
	main := newRepo(t)

	_, statusErr := r.RunInWorktree(main, safegit.Offline, "status", "--porcelain")
	_, err := r.RunInWorktree(main, safegit.Offline, "config", "sfy.probe", "set")

	if statusErr == nil {
		t.Error("RunInWorktree ran git status")
	}
	if err == nil {
		t.Fatal("RunInWorktree ran git config")
	}
	if value, err := r.Shared(find(t, main), safegit.Offline, "config", "--get", "sfy.probe"); err == nil {
		t.Errorf("sfy.probe = %q, want no value", value)
	}
}

func TestSharedUpdateRefRefusesAStaleOldSha(t *testing.T) {
	r := runner(t)
	main, next := mergeRepo(t)
	start := revParse(t, main, "refs/heads/main")

	_, err := r.Shared(find(t, main), safegit.Offline, "update-ref", "refs/heads/next", start, start)

	if err == nil {
		t.Fatal("update-ref passed with a stale old sha")
	}
	if now := revParse(t, main, "refs/heads/next"); now != next {
		t.Errorf("refs/heads/next moved to %s", now)
	}
}
