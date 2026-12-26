// Package starthook asks the start_hook command whether a queued task may start.
package starthook

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/engine"
)

// waitDelay ends the read of the output when a child outside the process group keeps it open.
const waitDelay = 100 * time.Millisecond

// Hook runs one command line for each question.
type Hook struct {
	Command string
	// Factory and Home are the name and the factory folder of the factory that asks.
	Factory, Home string
}

// question is the JSON object that the command reads on stdin.
type question struct {
	Version int     `json:"version"`
	Event   string  `json:"event"`
	Factory string  `json:"factory"`
	Home    string  `json:"home"`
	Task    string  `json:"task"`
	Repo    string  `json:"repo"`
	Machine machine `json:"machine"`
}

type machine struct {
	Active int `json:"active"`
	Max    int `json:"max"`
}

// Ask runs the command with sh and returns false when the first line of its output is "wait".
// It returns true with an error when the command fails, answers something else, or still runs at deadline.
func (h Hook) Ask(q engine.StartQuestion, deadline time.Time) (bool, error) {
	in, err := json.Marshal(question{
		Version: 1, Event: "start", Factory: h.Factory, Home: h.Home,
		Task: q.Task, Repo: q.Repo, Machine: machine{Active: q.Active, Max: q.Max},
	})
	if err != nil {
		return true, err
	}
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", h.Command)
	cmd.Stdin = bytes.NewReader(in)
	// The command gets its own process group, so the deadline also ends the programs that it started.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = waitDelay
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return true, ctx.Err()
	}
	if err != nil {
		return true, err
	}
	switch answer, _, _ := strings.Cut(string(out), "\n"); answer {
	case "start":
		return true, nil
	case "wait":
		return false, nil
	default:
		return true, fmt.Errorf("answered %.100q, not start or wait", answer)
	}
}
