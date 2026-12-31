package safegit

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/envrun"
	"github.com/JacobJNilsson/simple-factory/internal/factoryenv"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

// gitTimeout bounds one git call, so that a stuck remote cannot hold sfy without end.
const gitTimeout = 5 * time.Minute

// Network says whether a git call may reach a remote, and whether that remote may be a local path.
type Network int

const (
	// Offline is a call that reaches no remote.
	Offline Network = iota
	// Remote is a call that reaches a remote with the operator's login settings. It refuses a local path as the remote.
	Remote
	// LocalRemote is a call whose remote is a local path or a file:// URL, as LocalURL decides.
	LocalRemote
)

// setting is one config key and value that a git call gets with the scope of a -c option.
type setting struct{ key, value string }

// Runner runs git with settings that no repo can change.
// It holds sfy's own git folder and the operator's login settings, which it reads once in New.
type Runner struct {
	// home is the factory folder, whose env file each call gets.
	home   string
	folder string
	login  []setting
	// loginErr is the error from reading the login settings, or nil. Every call that reaches a remote returns it.
	loginErr error
}

// Folder returns sfy's own git folder in the factory folder home. No task workspace is inside it.
func Folder(home string) string {
	return filepath.Join(home, "git")
}

// New returns a Runner whose own git folder is Folder(home). It makes that folder.
func New(home string) *Runner {
	return newRunner(home, configFiles{})
}

func newRunner(home string, files configFiles) *Runner {
	folder := Folder(home)
	r := &Runner{home: home, folder: folder}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		r.loginErr = err
		return r
	}
	r.login, r.loginErr = readLogin(folder, files)
	return r
}

// LocalURL reports whether url is an absolute path or a file:// URL.
func LocalURL(url string) bool {
	return filepath.IsAbs(url) || strings.HasPrefix(url, "file://")
}

// Clone clones url into dir. It may read a local path only when url passes LocalURL.
func (r *Runner) Clone(url, dir string) error {
	_, err := r.run(r.folder, networkOf(url), nil, "clone", "--", url, dir)
	return err
}

// run starts git in dir with the settings of n and the variables in vars, such as GIT_DIR. A failed git process gives an *Error.
// After a failed read of the login settings, a call that reaches a remote starts no git and returns the read's error.
func (r *Runner) run(dir string, n Network, vars []string, args ...string) (string, error) {
	if n != Offline && r.loginErr != nil {
		return "", fmt.Errorf("git %s: read the login settings: %w", subcommand(args), r.loginErr)
	}
	// A refused file gives no entries, and a session start reports why.
	fileEnv, _ := factoryenv.Read(r.home)
	out, err := start(dir, append(environment(envrun.Overlay(os.Environ(), fileEnv), r.settings(n)), vars...), args)
	return strings.TrimSpace(out), err
}

// settings returns the config that every call of network n gets. The login settings come last.
func (r *Runner) settings(n Network) []setting {
	fileAccess := "never"
	if n == LocalRemote {
		fileAccess = "always"
	}
	fixed := []setting{
		{"core.hooksPath", "/dev/null"},
		{"core.fsmonitor", "false"},
		{"protocol.ext.allow", "never"},
		{"protocol.file.allow", fileAccess},
		{"gc.auto", "0"},
		{"maintenance.auto", "false"},
		{"submodule.recurse", "false"},
		{"fetch.recurseSubmodules", "false"},
		{"push.recurseSubmodules", "no"},
	}
	return append(fixed, r.login...)
}

// environment returns the inherited environment without git's variables, plus the settings in git's GIT_CONFIG_COUNT form.
// That form allows an = in a key, which a credential URL may hold, and keeps the values out of the arguments.
func environment(inherited []string, settings []setting) []string {
	env := append(baseEnv(inherited), "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_COUNT="+strconv.Itoa(len(settings)))
	for i, s := range settings {
		n := strconv.Itoa(i)
		env = append(env, "GIT_CONFIG_KEY_"+n+"="+s.key, "GIT_CONFIG_VALUE_"+n+"="+s.value)
	}
	return env
}

// globalConfigVariable names the variable that replaces git's global config file.
const globalConfigVariable = "GIT_CONFIG_GLOBAL"

// baseEnv drops each GIT_ variable apart from the identity in GIT_AUTHOR_ and GIT_COMMITTER_, and from globalConfigVariable.
// A worker or a reviewer loses globalConfigVariable too, because the file it names can name programs that git runs.
// It also drops SSH_ASKPASS, because it names a program.
func baseEnv(inherited []string) []string {
	restricted := protocol.Restricted(envValue(inherited, "SFY_AGENT"))
	return slices.DeleteFunc(slices.Clone(inherited), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		switch name {
		case "SSH_ASKPASS":
			return true
		case globalConfigVariable:
			return restricted
		}
		identity := strings.HasPrefix(name, "GIT_AUTHOR_") || strings.HasPrefix(name, "GIT_COMMITTER_")
		return strings.HasPrefix(name, "GIT_") && !identity
	})
}

// envValue returns the last value of name in env, or "" when env has no such entry. The last entry is the one a process gets.
func envValue(env []string, name string) string {
	value := ""
	for _, kv := range env {
		if key, v, _ := strings.Cut(kv, "="); key == name {
			value = v
		}
	}
	return value
}

// start runs git in dir with env and returns its output as it is.
func start(dir string, env, args []string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = env
	// WaitDelay stops a git child that ignores the kill from holding the call open.
	cmd.WaitDelay = 10 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		// Git names a config file by its path, and an error of sfy names a variable and never its value.
		if path := envValue(env, globalConfigVariable); path != "" {
			message = strings.ReplaceAll(message, path, "$"+globalConfigVariable)
		}
		return "", &Error{Subcommand: subcommand(args), Stderr: message, Err: err}
	}
	return stdout.String(), nil
}

// Error reports a failed git call. It holds no other argument than the subcommand, because a URL may hold a login.
type Error struct {
	// Subcommand is the git subcommand, such as fetch, or "" when the call had none.
	Subcommand string
	// Stderr is what git wrote to its error output, with $GIT_CONFIG_GLOBAL in place of the path in that variable.
	Stderr string
	// Err is the error of the process, such as an *exec.ExitError.
	Err error
}

func (e *Error) Error() string {
	return fmt.Sprintf("git %s: %v: %s", e.Subcommand, e.Err, e.Stderr)
}

func (e *Error) Unwrap() error { return e.Err }

// subcommand returns the first argument that is not an option, or "" when there is none.
func subcommand(args []string) string {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return ""
}
