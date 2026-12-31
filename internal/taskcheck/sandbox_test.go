package taskcheck_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/taskcheck"
)

func TestWrapOnLinuxBindsTheWritePathsAndHidesTheDeniedOnes(t *testing.T) {
	dir, tmp, secret, token := t.TempDir(), t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "sfy.sock")
	if err := os.WriteFile(token, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	argv, err := taskcheck.Sandbox{DenyRead: []string{secret, token, "/no/such/path"}}.Wrap("linux", dir, tmp, []string{"sh", "-c", "true"})

	if err != nil {
		t.Fatal(err)
	}
	line := " " + strings.Join(argv, " ") + " "
	for _, want := range []string{" bwrap ", " --ro-bind / / ", " --bind " + realPath(t, dir) + " ", " --tmpfs " + realPath(t, secret) + " ", " --ro-bind /dev/null " + realPath(t, token) + " ", " --chdir " + dir + " -- sh -c true "} {
		if !strings.Contains(line, want) {
			t.Errorf("argv lacks %q: %v", want, argv)
		}
	}
	if strings.Contains(line, "/no/such/path") {
		t.Errorf("argv names a missing path: %v", argv)
	}
}

func TestWrapOnLinuxBindsAWritableFolderAfterItHidesItsParent(t *testing.T) {
	hidden := t.TempDir()
	inner := filepath.Join(hidden, "session")
	if err := os.Mkdir(inner, 0o700); err != nil {
		t.Fatal(err)
	}
	sb := taskcheck.Sandbox{DenyRead: []string{hidden}, WritableInHidden: []string{inner}}

	argv, err := sb.Wrap("linux", t.TempDir(), t.TempDir(), []string{"true"})

	if err != nil {
		t.Fatal(err)
	}
	line := " " + strings.Join(argv, " ") + " "
	// The masks of the host's sockets may stand between the two mounts.
	tmpfs := strings.Index(line, " --tmpfs "+realPath(t, hidden)+" ")
	bind := strings.Index(line, " --bind "+realPath(t, inner)+" "+realPath(t, inner)+" ")
	if tmpfs < 0 || bind <= tmpfs {
		t.Errorf("argv lacks a --bind of %s after a --tmpfs of %s: %v", inner, hidden, argv)
	}
}

func TestWrapOnLinuxMasksSingleSocketsInARuntimeFolderThatTheCommandWrites(t *testing.T) {
	runtime := t.TempDir()
	written := filepath.Join(runtime, "cache")
	sockets := []string{"bus", "systemd/private", "docker.sock", "podman/podman.sock", "containerd/containerd.sock", "containerd/containerd.sock.ttrpc"}
	for _, dir := range []string{written, filepath.Join(runtime, "systemd"), filepath.Join(runtime, "podman"), filepath.Join(runtime, "containerd")} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range sockets {
		if err := os.WriteFile(filepath.Join(runtime, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("XDG_RUNTIME_DIR", runtime)

	argv, err := taskcheck.Sandbox{AllowWrite: []string{written}}.Wrap("linux", t.TempDir(), t.TempDir(), []string{"true"})

	if err != nil {
		t.Fatal(err)
	}
	line := " " + strings.Join(argv, " ") + " "
	for _, name := range sockets {
		if want := " --ro-bind /dev/null " + realPath(t, filepath.Join(runtime, name)) + " "; !strings.Contains(line, want) {
			t.Errorf("argv lacks %q: %v", want, argv)
		}
	}
	if strings.Contains(line, " --tmpfs "+realPath(t, runtime)+" ") {
		t.Errorf("argv hides the folder that holds a writable path: %v", argv)
	}
}

func TestWrapOnMacOSWritesTheProfileForSandboxExec(t *testing.T) {
	dir, tmp, secret := t.TempDir(), t.TempDir(), t.TempDir()
	inner := filepath.Join(secret, "session")
	if err := os.Mkdir(inner, 0o700); err != nil {
		t.Fatal(err)
	}
	sb := taskcheck.Sandbox{DenyRead: []string{secret}, WritableInHidden: []string{inner}}

	argv, err := sb.Wrap("darwin", dir, tmp, []string{"sh", "-c", "true"})

	if err != nil {
		t.Fatal(err)
	}
	if argv[0] != "sandbox-exec" || argv[1] != "-p" || !slices.Equal(argv[3:], []string{"--", "sh", "-c", "true"}) {
		t.Fatalf("argv = %v", argv)
	}
	// The last rule that matches wins, so the rules for the inner folder must end the profile, after its parent's denials.
	quoted := `(subpath "` + realPath(t, inner) + `")`
	last := "(allow file-read* " + quoted + ")\n(allow file-write* " + quoted + ")\n(allow network-outbound (remote unix-socket " + quoted + "))\n"
	earlier, found := strings.CutSuffix(argv[2], last)
	if !found {
		t.Errorf("profile does not end with %q:\n%s", last, argv[2])
	}
	parent := `(subpath "` + realPath(t, secret) + `")`
	for _, want := range []string{"(deny file-write*)", `(allow file-write* (subpath "` + realPath(t, dir) + `"))`, "(deny file-read* " + parent + ")", "(deny network-outbound (remote unix-socket " + parent + "))"} {
		if !strings.Contains(earlier, want) {
			t.Errorf("profile lacks %q before the rules of the inner folder:\n%s", want, argv[2])
		}
	}
}

func TestWrapIgnoresTheGitFileOfTheWorkspace(t *testing.T) {
	dir, tmp, gitDir := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: "+gitDir+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	argv, err := taskcheck.Sandbox{}.Wrap("linux", dir, tmp, []string{"true"})

	if err != nil || strings.Contains(strings.Join(argv, " "), realPath(t, gitDir)) {
		t.Fatalf("argv = %v, err = %v, want no write rule for the folder that .git names", argv, err)
	}
}

func TestStartShellLetsTheCommandWriteTheGivenGitFolder(t *testing.T) {
	prefix, log := recordingPrefix(t)
	r := taskcheck.Runner{Ctx: context.Background(), Timeout: time.Minute, Prefix: prefix}
	gitDir := t.TempDir()

	startShell(r, engine.ShellSpec{Dir: t.TempDir(), Command: "true", Sandbox: true, TaskCheck: true, GitDir: gitDir})

	// The prefix logs the sandbox's argv, which names each write path, whether or not the sandbox can run here.
	if lines := logged(t, log); !strings.Contains(strings.Join(lines, "\n"), realPath(t, gitDir)) {
		t.Fatalf("prefix log %q, want a write rule for %s", lines, gitDir)
	}
}

func TestWrapRefusesAnOperatingSystemWithoutASandbox(t *testing.T) {
	if _, err := (taskcheck.Sandbox{}).Wrap("plan9", "/", "/", nil); err == nil {
		t.Fatal("want an error")
	}
}

func realPath(t *testing.T, p string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

// needBwrap skips a test that runs a real bwrap where bwrap cannot create a sandbox, such as inside another sandbox.
func needBwrap(t *testing.T) {
	t.Helper()
	if _, err := os.Stat("/usr/bin/bwrap"); err != nil {
		t.Skip("no bwrap")
	}
	probe := taskcheck.Run(context.Background(), t.TempDir(), "true", time.Minute, func(_, _ string, argv []string) ([]string, error) {
		return append([]string{"bwrap", "--unshare-user", "--ro-bind", "/", "/", "--"}, argv...), nil
	})
	if probe.Err != nil {
		t.Skipf("bwrap cannot run here: %v %s", probe.Err, probe.Output)
	}
}

func TestRunInBwrapHidesTheGitHubLoginByDefault(t *testing.T) {
	needBwrap(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	login := filepath.Join(home, ".config", "gh")
	if err := os.MkdirAll(login, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(login, "hosts.yml"), []byte("token"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sb := taskcheck.Sandbox{DenyRead: cfg.DenyRead}
	wrap := func(d, tmp string, argv []string) ([]string, error) { return sb.Wrap("linux", d, tmp, argv) }

	res := taskcheck.Run(context.Background(), t.TempDir(), `test ! -e "$HOME/.config/gh/hosts.yml"`, time.Minute, wrap)

	if res.Err != nil {
		t.Fatalf("err = %v, output = %q", res.Err, res.Output)
	}
}

func TestRunInBwrapReadsAndWritesAWritableFolderInAHiddenOne(t *testing.T) {
	needBwrap(t)
	hidden := t.TempDir()
	inner := filepath.Join(hidden, "session")
	if err := os.Mkdir(inner, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(hidden, "key"), filepath.Join(inner, "in")} {
		if err := os.WriteFile(p, []byte("text"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sb := taskcheck.Sandbox{DenyRead: []string{hidden}, WritableInHidden: []string{inner}}
	wrap := func(d, tmp string, argv []string) ([]string, error) { return sb.Wrap("linux", d, tmp, argv) }
	command := "cp " + filepath.Join(inner, "in") + " " + filepath.Join(inner, "out") + " && test ! -e " + filepath.Join(hidden, "key")

	res := taskcheck.Run(context.Background(), t.TempDir(), command, time.Minute, wrap)

	if res.Err != nil {
		t.Fatalf("err = %v, output = %q", res.Err, res.Output)
	}
	got, err := os.ReadFile(filepath.Join(inner, "out"))
	if err != nil || string(got) != "text" {
		t.Errorf("out = %q, %v, want %q", got, err, "text")
	}
}

func TestRunInBwrapKeepsTheCommandInsideTheSandbox(t *testing.T) {
	needBwrap(t)
	dir, outside, secret := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(secret, "key"), []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}
	sb := taskcheck.Sandbox{DenyRead: []string{secret}}
	wrap := func(d, tmp string, argv []string) ([]string, error) { return sb.Wrap("linux", d, tmp, argv) }
	command := "touch ok && ! touch " + filepath.Join(outside, "no") + " && test ! -e " + filepath.Join(secret, "key")

	res := taskcheck.Run(context.Background(), dir, command, time.Minute, wrap)

	if res.Err != nil {
		t.Fatalf("err = %v, output = %q", res.Err, res.Output)
	}
	if _, err := os.Stat(filepath.Join(dir, "ok")); err != nil {
		t.Errorf("the command could not write its workspace: %v", err)
	}
}
