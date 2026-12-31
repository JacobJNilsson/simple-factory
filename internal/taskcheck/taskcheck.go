// Package taskcheck runs a task's check command for the engine, in a sandbox with the worker's path lists.
package taskcheck

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/agentprefix"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/envrun"
	"github.com/JacobJNilsson/simple-factory/internal/factoryenv"
)

// MaxOutput is how many bytes of output a result keeps. The kept bytes are the last ones.
const MaxOutput = 8 << 10

// waitDelay is how long to wait for the output pipes after the command ends or is killed.
const waitDelay = 10 * time.Second

// Wrapper turns argv into the argv that runs it in dir, and may restrict it. tmp is the command's own temp folder.
type Wrapper func(dir, tmp string, argv []string) ([]string, error)

// Runner starts checks for the engine.
type Runner struct {
	// Ctx ends every running check.
	Ctx     context.Context
	Timeout time.Duration
	Sandbox Sandbox
	// Hidden lists the paths that every sandboxed command is denied, also one whose agent has its own deny_read list.
	// Sandbox.DenyRead holds them too.
	Hidden []string
	// Prefix is agent_prefix. Each task check runs behind it, outside the sandbox, and its zero value adds nothing.
	Prefix agentprefix.Prefix
	// Home is the factory folder, whose env file each command gets. When it is empty, commands get no such file.
	Home string
}

// environ returns the variables of sfy's environment that keep lets through, under the entries of the env file.
func (r Runner) environ(keep func(string) bool) []string {
	var out []string
	for _, e := range os.Environ() {
		if name, _, _ := strings.Cut(e, "="); keep(name) {
			out = append(out, e)
		}
	}
	// A refused file gives no entries, and a session start reports why.
	fileEnv, _ := factoryenv.Read(r.Home)
	return envrun.Overlay(out, fileEnv)
}

// Start runs command in dir on a new goroutine and calls done with the result.
// The engine calls Start only for a task check, so the command always runs behind Prefix.
func (r Runner) Start(dir, command string, done func(engine.CheckResult)) {
	wrap := func(dir, tmp string, argv []string) ([]string, error) {
		return r.Sandbox.Wrap(runtime.GOOS, dir, tmp, argv)
	}
	goCheck(done, func() engine.CheckResult {
		return runWith(r.Ctx, dir, command, r.Timeout, r.prefixed(wrap), r.environ(outsideTmux(keepAll)))
	})
}

// goCheck runs check on a new goroutine and calls done once with its result.
// A panic in check becomes a result with an error, and done runs outside the recovered part.
func goCheck(done func(engine.CheckResult), check func() engine.CheckResult) {
	go func() {
		var res engine.CheckResult
		if err := engine.Safely(func() error {
			res = check()
			return nil
		}); err != nil {
			res = engine.CheckResult{Err: err}
		}
		done(res)
	}()
}

// prefixed returns wrap with Prefix in front of its argv, so the prefix runs outside the sandbox.
// The wrapper first probes the prefix, and a failed probe returns its error and runs no command.
func (r Runner) prefixed(wrap Wrapper) Wrapper {
	return func(dir, tmp string, argv []string) ([]string, error) {
		if err := r.Prefix.Probe(r.Ctx); err != nil {
			return nil, err
		}
		wrapped, err := wrap(dir, tmp, argv)
		if err != nil {
			return nil, err
		}
		return r.Prefix.Wrap(wrapped), nil
	}
}

// StartShell runs a shell agent's command with the agent's own lists, on a new goroutine, and calls done with the result.
// An agent with sandbox set to false runs with no sandbox. Only a task check runs behind Prefix.
// The result holds the files of the drop folder, which StartShell creates.
func (r Runner) StartShell(spec engine.ShellSpec, done func(engine.CheckResult)) {
	box := r.Sandbox
	if spec.DenyRead != nil {
		box.DenyRead = append(slices.Clone(r.Hidden), *spec.DenyRead...)
	}
	if spec.AllowWrite != nil {
		box.AllowWrite = slices.Clone(*spec.AllowWrite)
	}
	var mkErr error
	if spec.Drop != "" {
		mkErr = os.MkdirAll(spec.Drop, 0o700)
		box.AllowWrite = append(box.AllowWrite, spec.Drop)
	}
	if spec.GitDir != "" {
		box.AllowWrite = append(box.AllowWrite, spec.GitDir)
	}
	wrap := func(dir, tmp string, argv []string) ([]string, error) {
		if mkErr != nil {
			return nil, mkErr
		}
		if !spec.Sandbox {
			return argv, nil
		}
		return box.Wrap(runtime.GOOS, dir, tmp, argv)
	}
	if spec.TaskCheck {
		wrap = r.prefixed(wrap)
	}
	keep := keepAll
	if spec.PassEnv != nil {
		keep = keepOnly(*spec.PassEnv)
	}
	if spec.Sandbox {
		keep = outsideTmux(keep)
	}
	goCheck(done, func() engine.CheckResult {
		res := runWith(r.Ctx, spec.Dir, spec.Command, r.Timeout, wrap, r.environ(keep))
		res.Drops = readDrops(spec.Drop)
		return res
	})
}

// shellBase lists the variables that a shell agent with its own pass_env list keeps besides that list and the LC_ variables.
var shellBase = []string{"HOME", "USER", "LOGNAME", "SHELL", "TERM", "LANG", "PATH"}

// keepAll keeps every variable of sfy's environment that checkEnv lets through.
func keepAll(string) bool { return true }

// keepOnly keeps the variables of shellBase, the LC_ variables and the named ones.
func keepOnly(names []string) func(string) bool {
	return func(name string) bool {
		return slices.Contains(shellBase, name) || slices.Contains(names, name) || strings.HasPrefix(name, "LC_")
	}
}

// outsideTmux drops the variables that point at the tmux server of sfy from what keep lets through.
// The sandbox hides that server, and without them a command can start a tmux of its own.
func outsideTmux(keep func(string) bool) func(string) bool {
	return func(name string) bool { return name != "TMUX" && name != "TMUX_PANE" && keep(name) }
}

// readDrops returns the .md files of a drop folder in name order. A folder that cannot be read gives none.
func readDrops(dir string) [][]byte {
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out [][]byte
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if b, err := os.ReadFile(filepath.Join(dir, e.Name())); err == nil {
			out = append(out, b)
		}
	}
	return out
}

// runWith runs `sh -c command` in dir and waits for it. The command gets its own session, no stdin and the environment that checkEnv makes from environ.
// A timeout or the end of ctx kills the whole process group.
func runWith(ctx context.Context, dir, command string, timeout time.Duration, wrap Wrapper, environ []string) engine.CheckResult {
	start := time.Now()
	out := &tailBuffer{max: MaxOutput}
	timedOut, err := run(ctx, dir, command, timeout, wrap, environ, out)
	text, cut := out.String()
	return engine.CheckResult{Output: text, Cut: cut, Err: err, TimedOut: timedOut, Took: time.Since(start)}
}

// run reports whether the timeout, and not ctx, stopped the command.
func run(ctx context.Context, dir, command string, timeout time.Duration, wrap Wrapper, environ []string, out *tailBuffer) (timedOut bool, err error) {
	tmp, err := os.MkdirTemp("", "sfy-check-")
	if err != nil {
		return false, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	argv, err := wrap(dir, tmp, []string{"sh", "-c", command})
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir, cmd.Env = dir, checkEnv(environ, tmp)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = waitDelay
	err = cmd.Run()
	return err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded), err
}

// checkEnv returns environ without the session identity of sfy and without the git variables that point at another repository.
// The command gets tmp as its temp folder and no git prompts.
func checkEnv(environ []string, tmp string) []string {
	var out []string
	for _, e := range environ {
		name, _, _ := strings.Cut(e, "=")
		if strings.HasPrefix(name, "SFY_") || isGitLocation(name) || name == "TMPDIR" {
			continue
		}
		out = append(out, e)
	}
	return append(out, "TMPDIR="+tmp, "GIT_TERMINAL_PROMPT=0")
}

func isGitLocation(name string) bool {
	switch name {
	case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY",
		"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE", "GIT_PREFIX":
		return true
	}
	return false
}
