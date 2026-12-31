// Package hostsocket lists where the sockets are through which a program could act outside its sandbox.
package hostsocket

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

// Paths returns the places of the sockets for the user whose home folder is userHome. A place may not exist.
// runtimes holds the user's runtime folders, which also hold sockets of programs that sfy cannot name, such as terminals and agents.
// sockets holds the sockets of sfy, tmux, the SSH agent, Docker, Podman and containerd, and the tmux folders.
// An empty userHome leaves out the sockets of sfy.
func Paths(userHome string) (runtimes, sockets []string, err error) {
	runtimes = []string{fmt.Sprintf("/run/user/%d", os.Getuid()), os.Getenv("XDG_RUNTIME_DIR")}
	sockets = []string{
		"/run/docker.sock", "/var/run/docker.sock",
		"/run/podman/podman.sock",
		"/run/containerd/containerd.sock", "/run/containerd/containerd.sock.ttrpc",
		os.Getenv("SSH_AUTH_SOCK"),
	}
	if userHome != "" {
		homes, err := config.FactoryFolders(userHome)
		if err != nil {
			return nil, nil, err
		}
		for _, home := range homes {
			sockets = append(sockets, filepath.Join(home, config.SocketName))
		}
	}
	folders := tmuxFolders()
	sockets = append(sockets, folders...)
	// TMUX holds the socket's path, then a comma and numbers of the server and the session.
	// A mask on a socket in a hidden tmux folder would also block the socket that a command's own tmux makes there.
	named, _, _ := strings.Cut(os.Getenv("TMUX"), ",")
	if !slices.ContainsFunc(folders, func(folder string) bool { return liesIn(folder, named) }) {
		sockets = append(sockets, named)
	}
	unset := func(p string) bool { return p == "" }
	return slices.DeleteFunc(runtimes, unset), slices.DeleteFunc(sockets, unset), nil
}

// tmuxFolders returns each folder that may hold the sockets of the user's tmux servers, once.
// The user's shell may set TMUX_TMPDIR, and sfy's own tmux calls use /tmp when the sfy process does not get it.
func tmuxFolders() []string {
	var folders []string
	for _, parent := range []string{os.Getenv("TMUX_TMPDIR"), os.Getenv(protocol.TmuxTempDirEnv), "/tmp"} {
		folder := filepath.Join(parent, fmt.Sprintf("tmux-%d", os.Getuid()))
		if parent != "" && !slices.Contains(folders, folder) {
			folders = append(folders, folder)
		}
	}
	return folders
}

// liesIn reports whether path is a direct entry of folder, also when a symbolic link gives one of them another name.
func liesIn(folder, path string) bool {
	a, errA := os.Stat(folder)
	b, errB := os.Stat(filepath.Dir(path))
	return errA == nil && errB == nil && os.SameFile(a, b)
}
