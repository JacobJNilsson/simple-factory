package taskcheck_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/agentprefix"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/taskcheck"
)

// unsandboxingPrefix returns a prefix script that runs the command behind the sandbox's argv with no sandbox.
// The command then runs on a machine that has no sandbox, with the environment that sfy gives a sandboxed command.
func unsandboxingPrefix(t *testing.T) agentprefix.Prefix {
	t.Helper()
	script := filepath.Join(t.TempDir(), "prefix")
	body := "#!/bin/sh\ncase \"$1\" in bwrap | sandbox-exec)\n\twhile [ \"$1\" != -- ]; do shift; done\n\tshift\nesac\nexec \"$@\"\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	return agentprefix.New([]string{script}, "")
}

func TestStartShellInTheSandboxGivesTheCommandNoTmuxVariables(t *testing.T) {
	t.Setenv("TMUX", "/no/such/socket,1,0")
	t.Setenv("TMUX_PANE", "%1")
	r := taskcheck.Runner{Ctx: context.Background(), Timeout: time.Minute, Prefix: unsandboxingPrefix(t)}
	spec := engine.ShellSpec{Dir: t.TempDir(), Command: `printf '%s/%s' "$TMUX" "$TMUX_PANE"`, Sandbox: true, TaskCheck: true}

	res := startShell(r, spec)

	if res.Err != nil || res.Output != "/" {
		t.Fatalf("output %q, %v, want both variables empty", res.Output, res.Err)
	}
}

func TestStartShellOutsideTheSandboxReturnsItsDrops(t *testing.T) {
	dir := t.TempDir()
	drop := filepath.Join(t.TempDir(), "drop", "2-gate")
	r := taskcheck.Runner{Ctx: context.Background(), Timeout: time.Minute}
	got := make(chan engine.CheckResult, 1)

	r.StartShell(engine.ShellSpec{Dir: dir, Command: "printf 'To: lead\\n\\nA gap.\\n' > " + drop + "/a.md", Drop: drop}, func(res engine.CheckResult) { got <- res })

	res := <-got
	if res.Err != nil {
		t.Fatalf("command failed: %v: %s", res.Err, res.Output)
	}
	if len(res.Drops) != 1 || string(res.Drops[0]) != "To: lead\n\nA gap.\n" {
		t.Fatalf("drops = %q, want the one file", res.Drops)
	}
}
