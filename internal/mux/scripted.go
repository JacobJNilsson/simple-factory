package mux

import (
	"fmt"
	"os"
	"path/filepath"
)

// Scripted returns a Mux that writes each command to sessions/<name>/launch.sh and starts m with /bin/sh and that script.
// A terminal tool such as tmux refuses a long command, and an agent's command holds its whole prompt.
// Put Scripted outside Prefixed, so name is the plain session name that the session folder has.
// CONTRACT: callers hold a Mux, as for Prefixed, so Scripted returns the interface.
func Scripted(m Mux, sessions string) Mux {
	return scripted{Mux: m, sessions: sessions}
}

type scripted struct {
	Mux
	sessions string
}

// Start writes the launch script and starts nothing when that write fails.
func (s scripted) Start(name, dir string, command []string) error {
	path, err := writeScript(filepath.Join(s.sessions, name), command)
	if err != nil {
		return fmt.Errorf("launch script: %w", err)
	}
	return s.Mux.Start(name, dir, []string{"/bin/sh", path})
}

// writeScript replaces dir/launch.sh with a script that runs command in its own pid, and returns the script's path.
// The rename makes the swap atomic, so a shell that reads the script never sees half of it.
func writeScript(dir string, command []string) (path string, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	// envrun.Clean removes env-* files in this folder, so the temporary name starts with launch- instead.
	f, err := os.CreateTemp(dir, "launch-*")
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
		}
	}()
	if _, err := f.WriteString("#!/bin/sh\nexec " + quoteWords(command) + "\n"); err != nil {
		return "", err
	}
	// os.CreateTemp creates the file with mode 0600, and a launch script has mode 0700.
	if err := f.Chmod(0o700); err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	path = filepath.Join(dir, "launch.sh")
	if err := os.Rename(f.Name(), path); err != nil {
		return "", err
	}
	return path, nil
}
