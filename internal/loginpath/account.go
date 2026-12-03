package loginpath

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"runtime"
	"strings"
)

// accountShell returns the current user's shell from the user database. Every error wraps ErrNoShell.
func accountShell(ctx context.Context) (string, error) {
	u, err := user.Current()
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrNoShell, err)
	}
	switch runtime.GOOS {
	case "linux":
		f, err := os.Open("/etc/passwd")
		if err != nil {
			return "", fmt.Errorf("%w: %w", ErrNoShell, err)
		}
		defer func() { _ = f.Close() }()
		return passwdShell(f, u.Username)
	case "darwin":
		out, err := exec.CommandContext(ctx, "dscl", ".", "-read", "/Users/"+u.Username, "UserShell").Output()
		if err != nil {
			return "", fmt.Errorf("%w: %w", ErrNoShell, err)
		}
		return dsclShell(string(out))
	default:
		return "", ErrNoShell
	}
}

// passwdShell returns field 7 of the passwd line whose field 1 is name.
func passwdShell(r io.Reader, name string) (string, error) {
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		fields := strings.Split(scanner.Text(), ":")
		if len(fields) == 7 && fields[0] == name && fields[6] != "" {
			return fields[6], nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("%w: %w", ErrNoShell, err)
	}
	return "", ErrNoShell
}

// dsclShell returns the value of the "UserShell: <path>" line that dscl prints.
func dsclShell(out string) (string, error) {
	for _, line := range strings.Split(out, "\n") {
		if sh, ok := strings.CutPrefix(line, "UserShell:"); ok && strings.TrimSpace(sh) != "" {
			return strings.TrimSpace(sh), nil
		}
	}
	return "", ErrNoShell
}
