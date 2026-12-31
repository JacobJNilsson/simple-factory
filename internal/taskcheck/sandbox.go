package taskcheck

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Sandbox holds the path lists of a worker's sandbox. A check runs under the same lists.
type Sandbox struct {
	// DenyRead lists the paths that the command may not read. A leading ~/ means the home folder.
	DenyRead []string
	// AllowWrite lists the paths that the command may write besides its workspace and its temp folder.
	AllowWrite []string
	// WritableInHidden lists folders below a path of DenyRead that the command may read and write all the same.
	WritableInHidden []string
}

// Wrap returns the argv that runs argv in dir under the sandbox. tmp is the one temp folder that the command may write.
// It uses bwrap on Linux and sandbox-exec on macOS. The command has no network limit.
// On Linux the command also cannot reach the Docker socket or the user's systemd bus.
func (s Sandbox) Wrap(goos, dir, tmp string, argv []string) ([]string, error) {
	write := existing(append([]string{dir, tmp}, s.AllowWrite...))
	deny := existing(s.DenyRead)
	inHidden := existing(s.WritableInHidden)
	switch goos {
	case "linux":
		return bwrapArgv(dir, write, append(deny, existing(hostSockets())...), inHidden, argv), nil
	case "darwin":
		return append([]string{"sandbox-exec", "-p", seatbeltProfile(write, deny, inHidden), "--"}, argv...), nil
	}
	return nil, fmt.Errorf("a sandboxed check is not supported on %s", goos)
}

// hostSockets lists the sockets that give a command control of the machine outside its sandbox:
// the Docker socket and the user's systemd bus.
func hostSockets() []string {
	paths := []string{"/run/docker.sock", "/var/run/docker.sock", fmt.Sprintf("/run/user/%d/bus", os.Getuid())}
	if runtime := os.Getenv("XDG_RUNTIME_DIR"); runtime != "" {
		paths = append(paths, filepath.Join(runtime, "bus"))
	}
	return paths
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
			out = append(out, "--tmpfs", p)
		}
	}
	// bwrap applies its mounts in order, so these go on top of the empty folders that hide their parents.
	for _, p := range inHidden {
		out = append(out, "--bind", p, p)
	}
	return append(append(out, "--chdir", dir, "--"), argv...)
}

// seatbeltProfile allows everything except writes outside the write paths and reads of the denied paths.
// The command may also read and write inHidden, even below a denied path.
func seatbeltProfile(write, deny, inHidden []string) string {
	var b strings.Builder
	b.WriteString("(version 1)\n(allow default)\n(deny file-write*)\n")
	b.WriteString(`(allow file-write* (literal "/dev/null") (literal "/dev/tty") (literal "/dev/dtracehelper") (regex #"^/dev/(fd|ttys?)[0-9]*$"))` + "\n")
	for _, p := range write {
		fmt.Fprintf(&b, "(allow file-write* (subpath %s))\n", seatbeltString(p))
	}
	for _, p := range deny {
		fmt.Fprintf(&b, "(deny file-read* (subpath %s))\n", seatbeltString(p))
	}
	// The last rule that matches wins, so these rules follow the denials.
	for _, p := range inHidden {
		fmt.Fprintf(&b, "(allow file-read* (subpath %[1]s))\n(allow file-write* (subpath %[1]s))\n", seatbeltString(p))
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
