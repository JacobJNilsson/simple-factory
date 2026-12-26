// Package agentproc records the process that runs an agent and reports whether that process still runs.
package agentproc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// ProcessFile is the name of the record that sfy run writes in a session folder before it replaces itself with the agent.
const ProcessFile = "process"

// Record names one process. The pid and the start of the process stay unique when the system reuses a pid.
type Record struct {
	Pid int `json:"pid"`
	// Start is the start time of the process as ps prints it. On Linux it moves when the clock is corrected.
	Start string `json:"start"`
	// Ticks is the start time in clock ticks since boot. It is zero on a system without /proc and in older records.
	Ticks uint64 `json:"ticks,omitempty"`
	// Boot is the id of the boot that Ticks counts from. It is empty when Ticks is zero.
	Boot string `json:"boot,omitempty"`
}

// Self returns the record of the calling process. An exec keeps the pid and the start, so the record names the replacement too.
func Self() (Record, error) {
	return Of(os.Getpid())
}

// Of returns the record of the running process pid. It fails when no such process runs.
func Of(pid int) (Record, error) {
	s, ok, err := start(pid)
	if err != nil {
		return Record{}, err
	}
	if !ok {
		return Record{}, fmt.Errorf("ps finds no process %d", pid)
	}
	r := Record{Pid: pid, Start: s}
	boot, err := bootID()
	// A system without /proc has no boot id, and its record holds the text of ps only.
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return Record{}, err
	}
	ticks, ok, err := startTicks(pid)
	if err != nil {
		return Record{}, err
	}
	if !ok {
		return Record{}, fmt.Errorf("/proc holds no process %d", pid)
	}
	r.Ticks, r.Boot = ticks, boot
	return r, nil
}

// Write saves r as JSON at path with mode 0600.
func Write(path string, r Record) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o600)
}

// Gone reports true only when path holds a record whose process no longer runs, or runs with another start.
// A missing or malformed file gives false and no error, because then nothing names a process.
func Gone(path string) (bool, error) {
	r, found, err := Read(path)
	if err != nil || !found {
		return false, err
	}
	same, err := sameStart(r)
	if err != nil {
		return false, err
	}
	return !same, nil
}

// Read returns the record at path. A missing or malformed file gives false and no error.
func Read(path string) (Record, bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Record{}, false, nil
	}
	if err != nil {
		return Record{}, false, err
	}
	var r Record
	if json.Unmarshal(b, &r) != nil || r.Pid <= 0 {
		return Record{}, false, nil
	}
	return r, true, nil
}

// maxDepth limits the walk up the parent chain, so a loop in the process table cannot stall Runs.
const maxDepth = 64

// Runs reports whether r names the calling process or one of its ancestors, with the same start.
// A failed ps or a failed read of /proc is an error and never a yes.
func Runs(r Record) (bool, error) {
	if r.Pid <= 0 {
		return false, nil
	}
	parents, err := parentTable()
	if err != nil {
		return false, err
	}
	pid := os.Getpid()
	for range maxDepth {
		if pid == r.Pid {
			return sameStart(r)
		}
		next, ok := parents[pid]
		if !ok || pid <= 1 || next == pid {
			return false, nil
		}
		pid = next
	}
	return false, nil
}

// parentTable maps the pid of each running process to the pid of its parent.
func parentTable() (map[int]int, error) {
	cmd := exec.CommandContext(context.Background(), "ps", "-A", "-o", "pid=", "-o", "ppid=")
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("ps -A -o pid= -o ppid=: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	parents := map[int]int{}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		pid, perr := strconv.Atoi(fields[0])
		ppid, qerr := strconv.Atoi(fields[1])
		if perr == nil && qerr == nil {
			parents[pid] = ppid
		}
	}
	return parents, nil
}

// sameStart reports whether the process r.Pid runs and started when r says.
// A record with ticks never compares the text of ps, because that text follows the wall clock.
func sameStart(r Record) (bool, error) {
	if r.Ticks == 0 {
		s, ok, err := start(r.Pid)
		return ok && s == r.Start, err
	}
	boot, err := bootID()
	if err != nil {
		return false, err
	}
	ticks, ok, err := startTicks(r.Pid)
	return ok && ticks == r.Ticks && boot == r.Boot, err
}

// bootID returns the id that Linux gives the running boot.
func bootID() (string, error) {
	b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(b)), err
}

// startTicks returns the start time of process pid in ticks since boot. It reports false when no such process runs.
func startTicks(pid int) (uint64, bool, error) {
	path := fmt.Sprintf("/proc/%d/stat", pid)
	b, err := os.ReadFile(path)
	// The read gives ESRCH when the process ends after the open.
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	ticks, err := statTicks(string(b))
	if err != nil {
		return 0, false, fmt.Errorf("%s: %w", path, err)
	}
	return ticks, true, nil
}

// statTicks returns the start time from the text of a /proc stat file, which is its field 22.
func statTicks(stat string) (uint64, error) {
	// Field 2 is the command name in brackets. The name can hold spaces and ")", so the count starts after the last ")".
	fields := strings.Fields(stat[strings.LastIndex(stat, ")")+1:])
	// fields starts at field 3.
	const startTime = 22 - 3
	if len(fields) <= startTime {
		return 0, errors.New("no start time field")
	}
	return strconv.ParseUint(fields[startTime], 10, 64)
}

// start returns the start time of process pid as ps prints it. It reports false when no such process runs.
func start(pid int) (string, bool, error) {
	cmd := exec.CommandContext(context.Background(), "ps", "-o", "lstart=", "-p", strconv.Itoa(pid))
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	s := strings.TrimSpace(string(out))
	var exit *exec.ExitError
	// ps exits 1 with no output when it finds no process with the pid.
	if errors.As(err, &exit) && exit.ExitCode() == 1 && s == "" && stderr.Len() == 0 {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("ps -o lstart= -p %d: %w: %s", pid, err, strings.TrimSpace(stderr.String()))
	}
	if s == "" {
		return "", false, nil
	}
	return s, true, nil
}
