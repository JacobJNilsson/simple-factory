// Package envrun starts a command with an environment that a file carries, so no value appears in argv.
package envrun

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/JacobJNilsson/simple-factory/internal/agentproc"
)

// recordFlag asks sfy run to record the session process before the exec.
const recordFlag = "--record"

// Wrap puts env in a 0600 file, because argv is visible to every user in ps. NUL separates the entries, because values may hold newlines.
// With record set, sfy run records the session process, so the CLI can later tell that it runs inside the session.
func Wrap(dir string, env []string, clean, record bool, bin string, cmd []string) ([]string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("envrun: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, fmt.Errorf("envrun: %w", err)
	}
	if err := Clean(dir); err != nil {
		return nil, err
	}
	// The error of an earlier start must not count for this one.
	if err := os.Remove(filepath.Join(dir, startErrorFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("envrun: %w", err)
	}
	f, err := os.CreateTemp(dir, "env-*")
	if err != nil {
		return nil, fmt.Errorf("envrun: %w", err)
	}
	_, werr := f.WriteString(strings.Join(env, "\x00"))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(f.Name())
		return nil, fmt.Errorf("envrun: %w", werr)
	}
	argv := []string{bin, "run"}
	if clean {
		argv = append(argv, "-i")
	}
	if record {
		argv = append(argv, recordFlag)
	}
	argv = append(argv, f.Name(), "--")
	return append(argv, cmd...), nil
}

// Clean removes the env files that earlier Wrap calls left in dir, for example after a failed start.
func Clean(dir string) error {
	old, err := filepath.Glob(filepath.Join(dir, "env-*"))
	if err != nil {
		return fmt.Errorf("envrun: %w", err)
	}
	for _, f := range old {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("envrun: %w", err)
		}
	}
	return nil
}

// Run unlinks the env file before it reads it, so no secret stays on disk. Run returns only on an error.
func Run(args []string) error {
	clean, record := false, false
	for len(args) > 0 && (args[0] == "-i" || args[0] == recordFlag) {
		clean = clean || args[0] == "-i"
		record = record || args[0] == recordFlag
		args = args[1:]
	}
	if len(args) < 3 || args[1] != "--" {
		return errors.New("usage: sfy run [-i] [--record] <envfile> -- <command> [args...]")
	}
	file, cmd := args[0], args[2:]
	f, err := os.Open(file)
	if err != nil {
		return fmt.Errorf("run: %w", err)
	}
	// Unlinking before the read leaves no file behind, whatever happens next.
	if err := os.Remove(file); err != nil {
		_ = f.Close()
		return fmt.Errorf("run: %w", err)
	}
	b, err := io.ReadAll(f)
	_ = f.Close()
	if err != nil {
		return fmt.Errorf("run: %w", err)
	}
	var listed []string
	if len(b) > 0 {
		listed = strings.Split(string(b), "\x00")
	}
	env := listed
	if !clean {
		env = Overlay(withoutToken(os.Environ()), listed)
	}
	err = start(filepath.Dir(file), cmd, env, record)
	// The terminal closes with this process, so only the file keeps the error for the lead.
	if record {
		if werr := os.WriteFile(filepath.Join(filepath.Dir(file), startErrorFile), []byte(err.Error()), 0o600); werr != nil {
			return errors.Join(err, fmt.Errorf("run: %w", werr))
		}
	}
	return err
}

// startErrorFile holds why sfy run could not run the command of a session.
const startErrorFile = "start-error"

// StartError returns why the last command of the session folder dir did not run, or "" when sfy run recorded no failure.
func StartError(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, startErrorFile))
	if err != nil {
		return ""
	}
	return string(b)
}

// start replaces this process with cmd, so it returns only an error.
func start(dir string, cmd, env []string, record bool) error {
	path, err := lookPath(cmd[0], env)
	if err != nil {
		return fmt.Errorf("run: %w", err)
	}
	// A failed record fails the run, because a session without a record cannot authenticate.
	if record {
		if err := writeRecord(filepath.Join(dir, agentproc.ProcessFile)); err != nil {
			return fmt.Errorf("run: %w", err)
		}
	}
	return fmt.Errorf("run: %s: %w", path, syscall.Exec(path, cmd, env))
}

// writeRecord saves the record of this process at path. The exec that follows keeps the pid and the start time.
func writeRecord(path string) error {
	self, err := agentproc.Self()
	if err != nil {
		return err
	}
	return agentproc.Write(path, self)
}

// withoutToken drops SFY_TOKEN from an inherited environment, so no session gets a token that it did not get from sfy.
func withoutToken(environ []string) []string {
	var out []string
	for _, e := range environ {
		if !strings.HasPrefix(e, "SFY_TOKEN=") {
			out = append(out, e)
		}
	}
	return out
}

// lookPath finds name on the PATH of env, the way the shell would after env -i.
// It sets PATH for this process without a restore, because Run replaces the process next.
func lookPath(name string, env []string) (string, error) {
	if strings.Contains(name, "/") {
		return name, nil
	}
	path := ""
	for _, e := range env {
		if v, ok := strings.CutPrefix(e, "PATH="); ok {
			path = v
		}
	}
	if err := os.Setenv("PATH", path); err != nil {
		return "", err
	}
	return exec.LookPath(name)
}

// Overlay returns base followed by extra, without the entries of base whose keys extra sets.
func Overlay(base, extra []string) []string {
	set := map[string]bool{}
	for _, e := range extra {
		k, _, _ := strings.Cut(e, "=")
		set[k] = true
	}
	var out []string
	for _, e := range base {
		if k, _, _ := strings.Cut(e, "="); !set[k] {
			out = append(out, e)
		}
	}
	return append(out, extra...)
}
