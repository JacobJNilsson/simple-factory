// Package hostsocket lists where the sockets are through which a program could act outside its sandbox.
package hostsocket

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/JacobJNilsson/simple-factory/internal/config"
)

// Paths returns the places of the sockets for the user whose home folder is userHome. A place may not exist.
// runtimes holds the user's runtime folders, which also hold sockets of programs that sfy cannot name, such as terminals and agents.
// sockets holds the sockets of sfy, tmux, the SSH agent, Docker, Podman and containerd, and the tmux folder.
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
	tmuxFolder := filepath.Join(cmp.Or(os.Getenv("TMUX_TMPDIR"), "/tmp"), fmt.Sprintf("tmux-%d", os.Getuid()))
	sockets = append(sockets, tmuxFolder)
	// TMUX holds the socket's path, then a comma and numbers of the server and the session.
	// A mask on a socket in the hidden tmux folder would also block the socket that a command's own tmux makes there.
	if named, _, _ := strings.Cut(os.Getenv("TMUX"), ","); !liesIn(tmuxFolder, named) {
		sockets = append(sockets, named)
	}
	unset := func(p string) bool { return p == "" }
	return slices.DeleteFunc(runtimes, unset), slices.DeleteFunc(sockets, unset), nil
}

// liesIn reports whether path is a direct entry of folder, also when a symbolic link gives one of them another name.
func liesIn(folder, path string) bool {
	a, errA := os.Stat(folder)
	b, errB := os.Stat(filepath.Dir(path))
	return errA == nil && errB == nil && os.SameFile(a, b)
}
