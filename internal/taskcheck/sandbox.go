package taskcheck

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/JacobJNilsson/simple-factory/internal/config"
)

// Sandbox holds the path lists of a worker's sandbox. A check runs under the same lists.
type Sandbox struct {
	// DenyRead lists the paths that the command may not read. A leading ~/ means the home folder.
	DenyRead []string
	// AllowWrite lists the paths that the command may write besides its workspace and its temp folder.
	AllowWrite []string
	// WritableInHidden lists folders below a path of DenyRead that the command may read and write all the same.
	WritableInHidden []string
	// UserHome is the user's home folder, whose factories have sfy sockets that the command may not reach.
	// When it is empty, the sandbox looks for no factory.
	UserHome string
}

// Wrap returns the argv that runs argv in dir under the sandbox. tmp is the one temp folder that the command may write.
// It uses bwrap on Linux and sandbox-exec on macOS. The command keeps the network, but cannot connect to the sockets of hostSockets.
func (s Sandbox) Wrap(goos, dir, tmp string, argv []string) ([]string, error) {
	write := existing(append([]string{dir, tmp}, s.AllowWrite...))
	sockets, err := hostSockets(s.UserHome, write)
	if err != nil {
		return nil, err
	}
	deny := append(existing(s.DenyRead), sockets...)
	inHidden := existing(s.WritableInHidden)
	switch goos {
	case "linux":
		return bwrapArgv(dir, write, deny, inHidden, argv), nil
	case "darwin":
		return append([]string{"sandbox-exec", "-p", seatbeltProfile(write, deny, inHidden), "--"}, argv...), nil
	}
	return nil, fmt.Errorf("a sandboxed check is not supported on %s", goos)
}

// hostSockets returns the existing sockets, and folders of sockets, through which a command could act outside its sandbox.
// They are the runtime folders and the sockets of sfy, tmux, the SSH agent, Docker, Podman and containerd. write lists the command's writable paths.
func hostSockets(userHome string, write []string) ([]string, error) {
	paths := []string{
		"/run/docker.sock", "/var/run/docker.sock",
		"/run/podman/podman.sock",
		"/run/containerd/containerd.sock", "/run/containerd/containerd.sock.ttrpc",
		os.Getenv("SSH_AUTH_SOCK"),
	}
	// A runtime folder also holds the sockets of programs that this list does not know, such as terminal programs and agents.
	runtimes := existing([]string{fmt.Sprintf("/run/user/%d", os.Getuid()), os.Getenv("XDG_RUNTIME_DIR")})
	for _, runtime := range slices.Compact(runtimes) {
		if !holds(runtime, write) {
			paths = append(paths, runtime)
			continue
		}
		// An empty folder in its place would hide the writable path too.
		for _, name := range []string{"bus", "systemd/private", "podman/podman.sock", "containerd/containerd.sock", "containerd/containerd.sock.ttrpc"} {
			paths = append(paths, filepath.Join(runtime, name))
		}
	}
	if userHome != "" {
		homes, err := config.FactoryFolders(userHome)
		if err != nil {
			return nil, err
		}
		for _, home := range homes {
			paths = append(paths, filepath.Join(home, config.SocketName))
		}
	}
	tmuxFolder := filepath.Join(cmp.Or(os.Getenv("TMUX_TMPDIR"), "/tmp"), fmt.Sprintf("tmux-%d", os.Getuid()))
	paths = append(paths, tmuxFolder)
	// TMUX holds the socket's path, then a comma and numbers of the server and the session.
	// A mask on a socket in the hidden tmux folder would also block the socket that a command's own tmux makes there.
	if named, _, _ := strings.Cut(os.Getenv("TMUX"), ","); !liesIn(tmuxFolder, named) {
		paths = append(paths, named)
	}
	return existing(paths), nil
}

// holds reports whether one of paths is folder or lies below it. All of them have their symbolic links resolved.
func holds(folder string, paths []string) bool {
	return slices.ContainsFunc(paths, func(p string) bool {
		rel, err := filepath.Rel(folder, p)
		return err == nil && filepath.IsLocal(rel)
	})
}

// liesIn reports whether path is a direct entry of folder, also when a symbolic link gives one of them another name.
func liesIn(folder, path string) bool {
	a, errA := os.Stat(folder)
	b, errB := os.Stat(filepath.Dir(path))
	return errA == nil && errB == nil && os.SameFile(a, b)
}

// bwrapArgv mounts the root read-only, makes the write paths writable, hides the denied paths, and then mounts inHidden writable.
func bwrapArgv(dir string, write, deny, inHidden, argv []string) []string {
	out := []string{"bwrap", "--die-with-parent", "--unshare-user", "--unshare-pid", "--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc"}
	for _, p := range write {
		out = append(out, "--bind", p, p)
	}
	for _, p := range deny {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			out = append(out, "--ro-bind", "/dev/null", p)
		} else {
			// tmux refuses a socket folder that other users can open.
			out = append(out, "--perms", "0700", "--tmpfs", p)
		}
	}
	// bwrap applies its mounts in order, so these go on top of the empty folders that hide their parents.
	for _, p := range inHidden {
		out = append(out, "--bind", p, p)
	}
	return append(append(out, "--chdir", dir, "--"), argv...)
}

// seatbeltProfile allows everything except writes outside the write paths, reads of the denied paths
// and connections to sockets at or below a denied path.
// The command may also read, write and connect to sockets in inHidden, even below a denied path.
func seatbeltProfile(write, deny, inHidden []string) string {
	var b strings.Builder
	b.WriteString("(version 1)\n(allow default)\n(deny file-write*)\n")
	b.WriteString(`(allow file-write* (literal "/dev/null") (literal "/dev/tty") (literal "/dev/dtracehelper") (regex #"^/dev/(fd|ttys?)[0-9]*$"))` + "\n")
	for _, p := range write {
		fmt.Fprintf(&b, "(allow file-write* (subpath %s))\n", seatbeltString(p))
	}
	for _, p := range deny {
		// A denial of file-read* does not cover a connect, so a socket needs the network rule.
		fmt.Fprintf(&b, "(deny network-outbound (remote unix-socket (subpath %[1]s)))\n(deny file-read* (subpath %[1]s))\n", seatbeltString(p))
	}
	// The last rule that matches wins, so these rules follow the denials.
	for _, p := range inHidden {
		fmt.Fprintf(&b, "(allow file-read* (subpath %[1]s))\n(allow file-write* (subpath %[1]s))\n(allow network-outbound (remote unix-socket (subpath %[1]s)))\n", seatbeltString(p))
	}
	return b.String()
}

func seatbeltString(p string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(p) + `"`
}

// existing returns the paths that exist, with ~/ expanded and symbolic links resolved.
// A sandbox cannot bind a missing path, and macOS names a folder by its resolved path.
func existing(paths []string) []string {
	var out []string
	for _, p := range paths {
		if rest, ok := strings.CutPrefix(p, "~/"); ok {
			home, err := os.UserHomeDir()
			if err != nil {
				continue
			}
			p = filepath.Join(home, rest)
		}
		if p == "" {
			continue
		}
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			out = append(out, resolved)
		}
	}
	return out
}
