package taskcheck_test

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/taskcheck"
)

// hostFolders is a machine of the test: each place where a sandbox looks for a socket is a folder of the test.
type hostFolders struct{ userHome, runtime, tmuxTmp, tmuxFolder, namedByTmux, sshAgent string }

// newHostFolders makes a second factory and the folders that hold the sockets, and points the environment at them.
func newHostFolders(t *testing.T) hostFolders {
	t.Helper()
	// A socket path has a short limit, so these folders lie directly in the temp folder.
	root, err := os.MkdirTemp("", "h")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	h := hostFolders{
		userHome:    filepath.Join(root, "u"),
		runtime:     filepath.Join(root, "r"),
		tmuxTmp:     filepath.Join(root, "t"),
		namedByTmux: filepath.Join(root, "named"),
		sshAgent:    filepath.Join(root, "agent"),
	}
	h.tmuxFolder = filepath.Join(h.tmuxTmp, "tmux-"+strconv.Itoa(os.Getuid()))
	for _, dir := range []string{h.secondFactory(), filepath.Join(h.runtime, "terminal"), h.tmuxFolder} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("XDG_RUNTIME_DIR", h.runtime)
	t.Setenv("TMUX_TMPDIR", h.tmuxTmp)
	t.Setenv("TMUX", h.namedByTmux+",1,0")
	t.Setenv("SSH_AUTH_SOCK", h.sshAgent)
	return h
}

func (h hostFolders) secondFactory() string {
	return filepath.Join(config.FactoriesDir(h.userHome), "second")
}

// sockets returns the path of one socket in each hidden place.
func (h hostFolders) sockets() []string {
	return []string{
		filepath.Join(h.secondFactory(), "sfy.sock"),
		filepath.Join(h.tmuxFolder, "default"),
		h.namedByTmux,
		h.sshAgent,
		// Another program's socket, which the sandbox knows only by the runtime folder that holds it.
		filepath.Join(h.runtime, "terminal", "control.sock"),
	}
}

// wrapOverFiles puts a plain file in each place of a socket, which is enough for the arguments, and wraps a command there.
func (h hostFolders) wrapOverFiles(t *testing.T, goos string) []string {
	t.Helper()
	for _, p := range h.sockets() {
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	argv, err := taskcheck.Sandbox{UserHome: h.userHome}.Wrap(goos, t.TempDir(), t.TempDir(), []string{"true"})
	if err != nil {
		t.Fatal(err)
	}
	return argv
}

// listen listens on a socket at path until the test ends.
func listen(t *testing.T, path string) {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
}

func TestWrapOnLinuxMasksTheSocketsOfTheHost(t *testing.T) {
	h := newHostFolders(t)

	argv := h.wrapOverFiles(t, "linux")

	line := " " + strings.Join(argv, " ") + " "
	tests := []struct{ name, want string }{
		{name: "second factory", want: "--ro-bind /dev/null " + realPath(t, filepath.Join(h.secondFactory(), "sfy.sock"))},
		{name: "tmux folder", want: "--perms 0700 --tmpfs " + realPath(t, h.tmuxFolder)},
		{name: "socket of TMUX", want: "--ro-bind /dev/null " + realPath(t, h.namedByTmux)},
		{name: "SSH agent", want: "--ro-bind /dev/null " + realPath(t, h.sshAgent)},
		{name: "runtime folder", want: "--perms 0700 --tmpfs " + realPath(t, h.runtime)},
	}
	// The sandbox looks for these two at fixed paths, so a machine without one has no row for it.
	for _, fixed := range []struct{ name, path, mask string }{
		{name: "Docker socket", path: "/run/docker.sock", mask: "--ro-bind /dev/null "},
		{name: "runtime folder of the user", path: "/run/user/" + strconv.Itoa(os.Getuid()), mask: "--perms 0700 --tmpfs "},
	} {
		if resolved, err := filepath.EvalSymlinks(fixed.path); err == nil {
			tests = append(tests, struct{ name, want string }{name: fixed.name, want: fixed.mask + resolved})
		}
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(line, " "+tt.want+" ") {
				t.Errorf("argv lacks %q: %v", tt.want, argv)
			}
		})
	}
	// A mask on a file in the hidden tmux folder would block the socket that a check's own tmux makes there.
	if file := realPath(t, filepath.Join(h.tmuxFolder, "default")); strings.Contains(line, file) {
		t.Errorf("argv masks %s besides its folder: %v", file, argv)
	}
}

func TestWrapHidesTheTmuxFolderOfTheUsersShell(t *testing.T) {
	h := newHostFolders(t)
	// The variables are those of the sfy process after a shell that sets TMUX_TMPDIR.
	t.Setenv("TMUX_TMPDIR", "")
	t.Setenv("SFY_TMUX_TMPDIR", h.tmuxTmp)

	argv := h.wrapOverFiles(t, "linux")

	line := " " + strings.Join(argv, " ") + " "
	want := " --perms 0700 --tmpfs " + realPath(t, h.tmuxFolder) + " "
	if !strings.Contains(line, want) {
		t.Errorf("argv lacks %q: %v", want, argv)
	}
}

func TestWrapOnMacOSDeniesTheConnectionToAHiddenSocket(t *testing.T) {
	h := newHostFolders(t)

	argv := h.wrapOverFiles(t, "darwin")

	for _, p := range []string{filepath.Join(h.secondFactory(), "sfy.sock"), h.tmuxFolder, h.sshAgent, h.runtime} {
		want := `(deny network-outbound (remote unix-socket (subpath "` + realPath(t, p) + `")))`
		if !strings.Contains(argv[2], want) {
			t.Errorf("profile lacks %q:\n%s", want, argv[2])
		}
	}
}

// TestDialHelper is the program that a sandboxed command runs to connect to the socket that DIAL names.
func TestDialHelper(t *testing.T) {
	path := os.Getenv("DIAL")
	if path == "" {
		t.Skip("run by a sandboxed command")
	}
	conn, err := (&net.Dialer{}).DialContext(context.Background(), "unix", path)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
}

// dial returns the shell command that connects to the socket at path, through TestDialHelper.
func dial(path string) string {
	return `DIAL="` + path + `" "` + os.Args[0] + `" -test.run='^TestDialHelper$'`
}

// failIfReached returns the shell line that ends the script with an error when the socket at path accepts a connection.
func failIfReached(path string) string {
	return "if " + dial(path) + " >/dev/null; then echo 'reached " + path + "'; exit 1; fi\n"
}

func TestRunInBwrapConnectsOnlyToTheSocketsOfTheCheck(t *testing.T) {
	needBwrap(t)
	h := newHostFolders(t)
	var command strings.Builder
	for _, p := range h.sockets() {
		listen(t, p)
		command.WriteString(failIfReached(p))
	}
	command.WriteString(dial("$TMPDIR/own"))
	t.Setenv("TMPDIR", filepath.Dir(h.userHome))
	sb := taskcheck.Sandbox{UserHome: h.userHome}
	wrap := func(d, tmp string, argv []string) ([]string, error) {
		listen(t, filepath.Join(tmp, "own"))
		return sb.Wrap("linux", d, tmp, argv)
	}

	res := taskcheck.Run(context.Background(), t.TempDir(), command.String(), time.Minute, wrap)

	if res.Err != nil {
		t.Fatalf("err = %v, output = %q", res.Err, res.Output)
	}
}

func TestRunInSeatbeltConnectsOnlyToTheSocketsOfTheCheck(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the check needs sandbox-exec of macOS")
	}
	h := newHostFolders(t)
	hidden := filepath.Join(h.userHome, "hidden")
	inner := filepath.Join(hidden, "inner")
	if err := os.MkdirAll(inner, 0o700); err != nil {
		t.Fatal(err)
	}
	sb := taskcheck.Sandbox{UserHome: h.userHome, DenyRead: []string{hidden}, WritableInHidden: []string{inner}}
	wrap := func(d, tmp string, argv []string) ([]string, error) { return sb.Wrap("darwin", d, tmp, argv) }

	plain := taskcheck.Run(context.Background(), t.TempDir(), "echo ran", time.Minute, wrap)

	if plain.Err != nil || plain.Output != "ran\n" {
		t.Fatalf("plain command: err = %v, output = %q", plain.Err, plain.Output)
	}

	var command strings.Builder
	for _, p := range append(h.sockets(), filepath.Join(hidden, "s")) {
		listen(t, p)
		command.WriteString(failIfReached(p))
	}
	listen(t, filepath.Join(inner, "s"))
	command.WriteString(dial("$TMPDIR/own") + " && " + dial(filepath.Join(inner, "s")))
	wrapWithOwnSocket := func(d, tmp string, argv []string) ([]string, error) {
		listen(t, filepath.Join(tmp, "own"))
		return wrap(d, tmp, argv)
	}

	res := taskcheck.Run(context.Background(), t.TempDir(), command.String(), time.Minute, wrapWithOwnSocket)

	if res.Err != nil {
		t.Fatalf("err = %v, output = %q", res.Err, res.Output)
	}
}

func TestStartRunsATmuxOfTheChecksOwn(t *testing.T) {
	needBwrap(t)
	if runtime.GOOS != "linux" {
		t.Skip("the check needs bwrap")
	}
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}
	h := newHostFolders(t)
	// TMUX names a socket outside the tmux folder, which the sandbox masks.
	listen(t, h.namedByTmux)
	r := taskcheck.Runner{Ctx: context.Background(), Timeout: time.Minute, Sandbox: taskcheck.Sandbox{UserHome: h.userHome}}
	got := make(chan engine.CheckResult, 1)

	r.Start(t.TempDir(), "tmux new-session -d && tmux kill-server", func(res engine.CheckResult) { got <- res })

	res := <-got
	if res.Err != nil {
		t.Fatalf("err = %v, output = %q", res.Err, res.Output)
	}
}
