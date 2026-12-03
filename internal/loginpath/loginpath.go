// Package loginpath asks the user's login shell for the folders on its PATH.
// A process that a desktop app or a service starts lacks the folders that the shell's startup files add, such as the Go folder.
package loginpath

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

var (
	// ErrNoShell means that neither SHELL nor the user database names an absolute shell path.
	ErrNoShell = errors.New("no login shell found")
	// ErrNoMarkers means that the shell's output lacks the start or the end marker around the PATH.
	ErrNoMarkers = errors.New("the login shell printed no PATH")
)

// waitDelay bounds the wait for the output pipe after the shell exits, because a child of the shell may keep the pipe open.
const waitDelay = time.Second

// Entries runs the login shell from the home folder with environ and returns its PATH entries in order.
// It drops empty, relative and repeated entries. On timeout the error wraps ctx.Err().
func Entries(ctx context.Context, environ []string) ([]string, error) {
	sh, err := shell(environ, func() (string, error) { return accountShell(ctx) })
	if err != nil {
		return nil, fmt.Errorf("loginpath: %w", err)
	}
	dir, err := home(environ)
	if err != nil {
		return nil, fmt.Errorf("loginpath: the login shell %s: %w", sh, err)
	}
	nonce, err := newNonce()
	if err != nil {
		return nil, fmt.Errorf("loginpath: %w", err)
	}
	start, end := "__SFY_PATH_START_"+nonce+"__", "__SFY_PATH_END_"+nonce+"__"

	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, sh, "-l", "-i", "-c", command(sh, start, end))
	cmd.Dir = dir
	cmd.Env = environ
	cmd.Stdout = &out
	// A new session leaves the interactive shell without a controlling terminal, so it cannot take the terminal from sfy.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return killGroup(cmd.Process.Pid) }
	cmd.WaitDelay = waitDelay
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("loginpath: the login shell %s: %w: %w", sh, ctx.Err(), err)
		}
		return nil, fmt.Errorf("loginpath: the login shell %s: %w", sh, err)
	}
	entries, err := parse(out.Bytes(), start, end)
	if err != nil {
		return nil, fmt.Errorf("loginpath: the login shell %s: %w", sh, err)
	}
	return entries, nil
}

// Merge returns path, then each entry of extra that path lacks, joined with ":".
func Merge(path string, extra []string) string {
	seen := map[string]bool{}
	for _, entry := range filepath.SplitList(path) {
		seen[entry] = true
	}
	merged := []string{}
	if path != "" {
		merged = append(merged, path)
	}
	for _, entry := range extra {
		if !seen[entry] {
			seen[entry] = true
			merged = append(merged, entry)
		}
	}
	return strings.Join(merged, ":")
}

// shell returns SHELL from environ when it is an absolute path, else the absolute path that account returns.
func shell(environ []string, account func() (string, error)) (string, error) {
	if sh := lookup(environ, "SHELL"); filepath.IsAbs(sh) {
		return sh, nil
	}
	sh, err := account()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(sh) {
		return "", ErrNoShell
	}
	return sh, nil
}

// home returns HOME from environ when it is an absolute path, else the current user's home folder.
func home(environ []string) (string, error) {
	if dir := lookup(environ, "HOME"); filepath.IsAbs(dir) {
		return dir, nil
	}
	u, err := user.Current()
	if err != nil {
		return "", fmt.Errorf("no home folder: %w", err)
	}
	if !filepath.IsAbs(u.HomeDir) {
		return "", fmt.Errorf("no home folder: the user database gives %q", u.HomeDir)
	}
	return u.HomeDir, nil
}

// lookup returns the last value of key in environ, as os/exec uses the last one.
func lookup(environ []string, key string) string {
	value := ""
	for _, kv := range environ {
		if k, v, ok := strings.Cut(kv, "="); ok && k == key {
			value = v
		}
	}
	return value
}

// command prints start, the PATH and end. Fish holds PATH as a list, so it joins the list with ":".
func command(sh, start, end string) string {
	path := `"$PATH"`
	if filepath.Base(sh) == "fish" {
		path = "(string join : $PATH)"
	}
	return "printf '%s%s%s' '" + start + "' " + path + " '" + end + "'"
}

// parse returns the absolute entries between the first start and the next end, with later repeats dropped.
func parse(out []byte, start, end string) ([]string, error) {
	_, rest, ok := bytes.Cut(out, []byte(start))
	if !ok {
		return nil, ErrNoMarkers
	}
	path, _, ok := bytes.Cut(rest, []byte(end))
	if !ok {
		return nil, ErrNoMarkers
	}
	seen := map[string]bool{}
	entries := []string{}
	for _, entry := range strings.Split(string(path), ":") {
		if filepath.IsAbs(entry) && !seen[entry] {
			seen[entry] = true
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

// newNonce returns 16 hex characters, so text that a startup file prints never matches a marker.
func newNonce() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// killGroup kills the shell's process group, so no child of the shell keeps running after a timeout.
func killGroup(pid int) error {
	err := syscall.Kill(-pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}
