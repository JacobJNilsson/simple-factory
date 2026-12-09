// Package agentprefix puts agent_prefix in front of a command and checks that the prefix works.
// The prefix must exec the command, so the command keeps the process id that sfy started.
package agentprefix

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/session"
)

// Prefix holds the words of agent_prefix. The zero value is the empty prefix, which changes no command.
type Prefix struct{ argv []string }

// New returns the prefix of words. A leading ~/ in the first word stands for userHome, as in deny_read.
func New(words []string, userHome string) Prefix {
	if len(words) == 0 {
		return Prefix{}
	}
	argv := slices.Clone(words)
	if rest, ok := strings.CutPrefix(argv[0], "~/"); ok {
		argv[0] = filepath.Join(userHome, rest)
	}
	return Prefix{argv: argv}
}

// Wrap returns a new list with the prefix in front of argv. The empty prefix returns argv itself.
func (p Prefix) Wrap(argv []string) []string {
	if len(p.argv) == 0 {
		return argv
	}
	return append(slices.Clone(p.argv), argv...)
}

// probeTimeout limits the probe, so a prefix that hangs, for example on an authentication prompt, cannot stop sfy.
const probeTimeout = 30 * time.Second

// maxOutput is how many bytes of the prefix's output the error keeps, so a chatty prefix cannot fill the lead's note.
const maxOutput = 1024

// Probe runs a shell behind the prefix that prints its own process id, and checks that it is the id that sfy started.
// It returns nil for the empty prefix, and a *session.PreflightError with CausePrefixFailed otherwise when the prefix does not work.
// When ctx ends, it returns the error of ctx, because a stopped sfy says nothing about the prefix.
func (p Prefix) Probe(ctx context.Context) error {
	if len(p.argv) == 0 {
		return nil
	}
	limited, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(limited, p.argv[0], append(slices.Clone(p.argv[1:]), "/bin/sh", "-c", "echo $$")...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// A prefix that forks may leave a child that holds the output open, so Wait stops reading after this delay.
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(limited.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("no answer within %s", probeTimeout)
	}
	if err != nil {
		return &session.PreflightError{Cause: session.CausePrefixFailed, Msg: p.runFailed(err, append(stdout.Bytes(), stderr.Bytes()...))}
	}
	if strings.TrimSpace(stdout.String()) != strconv.Itoa(cmd.Process.Pid) {
		return &session.PreflightError{Cause: session.CausePrefixFailed, Msg: fmt.Sprintf("agent_prefix (%s) did not keep the process id. It must exec the command, without variable expansion.", p.quoted())}
	}
	return nil
}

// runFailed returns the message for a prefix that could not run the probe, with the last maxOutput bytes of its output.
func (p Prefix) runFailed(err error, output []byte) string {
	if len(output) > maxOutput {
		output = output[len(output)-maxOutput:]
	}
	detail := err.Error()
	if text := strings.TrimSpace(string(output)); text != "" {
		detail += ": " + text
	}
	return fmt.Sprintf("agent_prefix cannot run a command (%s): %s. Fix agent_prefix, or remove it from the config.", p.quoted(), detail)
}

// quoted returns the prefix's words after the ~/ expansion, each in double quotes.
func (p Prefix) quoted() string { return strings.Trim(fmt.Sprintf("%q", p.argv), "[]") }
