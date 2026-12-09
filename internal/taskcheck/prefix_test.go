package taskcheck_test

// A task check runs behind agent_prefix, outside the sandbox, and other shell agent commands never do.
// A prefix that cannot run the check gives a PreflightError, and the check does not run.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/agentprefix"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/session"
	"github.com/JacobJNilsson/simple-factory/internal/taskcheck"
)

// recordingPrefix returns a prefix script that appends its arguments as one line to log and then execs them.
// The probe writes a line too, so a test looks for the line of its own command.
func recordingPrefix(t *testing.T) (prefix agentprefix.Prefix, log string) {
	t.Helper()
	dir := t.TempDir()
	log = filepath.Join(dir, "log")
	script := filepath.Join(dir, "prefix")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s\\n' \"$*\" >> '"+log+"'\nexec \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return agentprefix.New([]string{script}, ""), log
}

// logged returns the lines that recordingPrefix wrote. A missing log gives none.
func logged(t *testing.T, log string) []string {
	t.Helper()
	b, err := os.ReadFile(log)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func startShell(r taskcheck.Runner, spec engine.ShellSpec) engine.CheckResult {
	got := make(chan engine.CheckResult, 1)
	r.StartShell(spec, func(res engine.CheckResult) { got <- res })
	return <-got
}

func TestStartShellRunsOnlyTheTaskCheckBehindThePrefix(t *testing.T) {
	for _, c := range []struct {
		name       string
		taskCheck  bool
		wantPrefix bool
	}{
		{"task check", true, true},
		{"other command", false, false},
	} {
		prefix, log := recordingPrefix(t)
		r := taskcheck.Runner{Ctx: context.Background(), Timeout: time.Minute, Prefix: prefix}

		res := startShell(r, engine.ShellSpec{Dir: t.TempDir(), Command: "echo hello", TaskCheck: c.taskCheck})

		if res.Err != nil || res.Output != "hello\n" {
			t.Errorf("%s: result %v %q, want hello", c.name, res.Err, res.Output)
		}
		lines := logged(t, log)
		if ran := len(lines) > 0 && lines[len(lines)-1] == "sh -c echo hello"; ran != c.wantPrefix {
			t.Errorf("%s: prefix log %q, want the command behind the prefix: %v", c.name, lines, c.wantPrefix)
		}
	}
}

func TestStartWithAFailingPrefixRunsNoCommand(t *testing.T) {
	dir := t.TempDir()
	r := taskcheck.Runner{Ctx: context.Background(), Timeout: time.Minute, Prefix: agentprefix.New([]string{filepath.Join(dir, "missing")}, "")}
	got := make(chan engine.CheckResult, 1)

	r.Start(dir, "touch ran", func(res engine.CheckResult) { got <- res })

	res := <-got
	var bad *session.PreflightError
	if !errors.As(res.Err, &bad) || bad.Cause != session.CausePrefixFailed {
		t.Fatalf("err = %v, want a PreflightError with CausePrefixFailed", res.Err)
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the command ran: %v", err)
	}
}

func TestStartShellStopsAPrefixedCheckAtItsTimeout(t *testing.T) {
	prefix, _ := recordingPrefix(t)
	r := taskcheck.Runner{Ctx: context.Background(), Timeout: 200 * time.Millisecond, Prefix: prefix}
	begin := time.Now()

	res := startShell(r, engine.ShellSpec{Dir: t.TempDir(), Command: "sh -c 'sleep 30 & wait'", TaskCheck: true})

	if !res.TimedOut || res.Err == nil {
		t.Fatalf("result = %+v, want a timeout", res)
	}
	if took := time.Since(begin); took > 5*time.Second {
		t.Errorf("took %v, want the child stopped at the timeout", took)
	}
}

func TestStartShellRunsThePrefixOutsideTheSandbox(t *testing.T) {
	needBwrap(t)
	prefix, log := recordingPrefix(t)
	r := taskcheck.Runner{Ctx: context.Background(), Timeout: time.Minute, Prefix: prefix}

	res := startShell(r, engine.ShellSpec{Dir: t.TempDir(), Command: "true", Sandbox: true, TaskCheck: true})

	if res.Err != nil {
		t.Fatalf("err = %v, output = %q", res.Err, res.Output)
	}
	// The log is outside the sandbox's write paths, so only a prefix outside the sandbox can write it.
	lines := logged(t, log)
	if last := lines[len(lines)-1]; !strings.HasPrefix(last, "bwrap ") || !strings.HasSuffix(last, " sh -c true") {
		t.Fatalf("prefix log %q, want the prefix in front of bwrap", lines)
	}
}
