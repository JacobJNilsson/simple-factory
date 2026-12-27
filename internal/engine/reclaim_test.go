package engine_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/task"
	"github.com/JacobJNilsson/simple-factory/internal/workspace"
)

// commit adds the file name to the checked out branch of dir and returns the new commit.
func commit(t *testing.T, dir, name string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", name)
	git(t, dir, "commit", "-q", "-m", "add "+name)
	return git(t, dir, "rev-parse", "HEAD")
}

func TestALocalWorkerAfterAReturnedClaimKeepsTheCommitsOfTheProgram(t *testing.T) {
	cases := map[string]struct {
		pushAfterTake, accepted bool
	}{
		"a push before the take": {false, true},
		"a push after the take":  {true, false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
			for _, who := range []string{"AUTHOR", "COMMITTER"} {
				t.Setenv("GIT_"+who+"_NAME", "Test")
				t.Setenv("GIT_"+who+"_EMAIL", "test@example.com")
			}
			remote, repo, program := t.TempDir(), t.TempDir(), t.TempDir()
			git(t, remote, "init", "-q", "--bare", "-b", "main")
			git(t, repo, "init", "-q", "-b", "main")
			commit(t, repo, "base")
			git(t, repo, "remote", "add", "origin", remote)
			git(t, repo, "push", "-q", "origin", "main", "main:feat/x")
			git(t, repo, "branch", "-q", "--no-track", "feat/x", "main")
			git(t, program, "clone", "-q", "-b", "feat/x", remote, ".")
			v := newEnv(t)
			v.e = engine.New(v.st, v.l, v.ch, workspace.New(t.TempDir()), config.Config{ReviewRounds: 3, MaxWorkers: 2}, v.clock)
			engine.ApplyHooksInline(v.e)
			mustOK(t, v.run("lead", "", "task new", taskFile+"\n## Repo\n\n"+repo+"\n"))
			v.change(t, func(tk *task.Task) { tk.Reopened, tk.Branch, tk.PushURL = true, "feat/x", remote })
			pushed := commit(t, program, "first")
			git(t, program, "push", "-q", "origin", "feat/x")

			mustOK(t, v.claim("claim take", "r1"))
			if c.pushAfterTake {
				pushed = commit(t, program, "second")
				git(t, program, "push", "-q", "origin", "feat/x")
			}
			mustOK(t, v.claim("claim return", "r1"))
			v.tick(t)

			tk := v.state(t, "t1")
			local := commit(t, tk.Dir, "local")
			// The worker pushes with the recorded lease, so git refuses it when the remote branch moved after the take.
			push := exec.CommandContext(context.Background(), "git", "push", "-q", "--force-with-lease=feat/x:"+tk.Lease, "origin", "feat/x")
			push.Dir = tk.Dir
			out, err := push.CombinedOutput()

			tip := git(t, remote, "rev-parse", "feat/x")
			switch {
			case !c.accepted:
				if err == nil || tip != pushed {
					t.Fatalf("push = %v, remote at %s, want a refused push and %s\n%s", err, tip, pushed, out)
				}
			case err != nil || tip != local:
				t.Fatalf("push = %v, remote at %s, want %s\n%s", err, tip, local, out)
			default:
				// The pushed commit of the program must stay under the commit of the worker.
				git(t, remote, "merge-base", "--is-ancestor", pushed, tip)
			}
		})
	}
}
