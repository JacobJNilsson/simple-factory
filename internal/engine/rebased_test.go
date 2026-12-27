package engine_test

import (
	"context"
	"os/exec"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/task"
	"github.com/JacobJNilsson/simple-factory/internal/workspace"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestPushedAcceptsABranchThatTheProgramRewroteFromTheClaimedCommit(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
	remote, repo, program := t.TempDir(), t.TempDir(), t.TempDir()
	git(t, remote, "init", "-q", "--bare", "--initial-branch=main")
	git(t, repo, "clone", "-q", remote, ".")
	git(t, repo, "checkout", "-q", "-b", "main")
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "first")
	git(t, repo, "push", "-q", "origin", "main")
	git(t, repo, "checkout", "-q", "-b", "chore/pr")
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "work")
	git(t, repo, "push", "-q", "origin", "chore/pr")
	git(t, repo, "checkout", "-q", "main")

	v := newEnv(t)
	v.e = engine.New(v.st, v.l, v.ch, workspace.New(t.TempDir()), config.Config{ReviewRounds: 3, MaxWorkers: 2}, v.clock)
	mustOK(t, v.run("lead", "", "task new", taskFile+"\n## Repo\n\n"+repo+"\n\n## Branch\n\nchore/pr\n"))
	mustOK(t, v.claim("claim take", "r1"))
	git(t, program, "clone", "-q", "--branch", "chore/pr", remote, ".")
	git(t, program, "commit", "-q", "--amend", "--allow-empty", "-m", "rewritten work")
	git(t, program, "push", "-q", "--force-with-lease", "origin", "chore/pr")
	sha := git(t, program, "rev-parse", "HEAD")
	mustOK(t, v.event("1", "done", "Rewrote it."))
	mustOK(t, v.event("2", "verdict pass", "Good."))

	mustOK(t, v.event("3", "pushed "+sha, "Pushed it."))

	if got, tk := git(t, repo, "rev-parse", "chore/pr"), v.state(t, "t1"); got != sha || tk.State != task.Approved || tk.Lease != sha {
		t.Fatalf("branch at %s, t1 %s with lease %s, want %s approved", got, tk.State, tk.Lease, sha)
	}
}
