package main

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/agentproc"
	"github.com/JacobJNilsson/simple-factory/internal/identity"
)

// fakeClaude acts like the agent CLI, and runs the SessionStart hook at its start and the Stop hook command after each turn.
// A lead fails when the factory folder holds lead-exits, which exits at once, or lead-prints, which prints a line and exits 2 seconds later.
const fakeClaude = `#!/bin/sh
settings=
while [ $# -gt 0 ]; do
	if [ "$1" = "--settings" ]; then settings=$2; fi
	shift
done
# The test reads this copy of the environment to check that no session token is in it.
env > "$(dirname "$settings")/seen-env"
if [ "$SFY_AGENT" = lead ] && [ -e "$SFY_HOME/lead-exits" ]; then exit 1; fi
if [ "$SFY_AGENT" = lead ] && [ -e "$SFY_HOME/lead-prints" ]; then echo "Invalid API key. Run /login"; sleep 2; exit 1; fi
start_cmd=$(grep 'hook note-watch' "$settings" | head -n 1 | sed 's/.*"command": "\(.*\)",*$/\1/')
eval "$start_cmd" </dev/null >/dev/null
stop_hook() {
	cmd=$(grep 'hook turn-ended' "$settings" | sed 's/.*"command": "\(.*\)",*$/\1/')
	# Exit code 2 keeps the turn going, as in Claude Code, so the next turn end runs the hook again.
	for i in 1 2 3 4 5 6 7 8; do
		eval "$cmd" </dev/null
		[ $? -eq 2 ] || break
	done
}
case "$SFY_AGENT" in
worker-*)
	sfy report done "done"
	stop_hook
	;;
review-*)
	sfy verdict pass 'The result meets the goal.'
	stop_hook
	;;
esac
exec sleep 600
`

// runSfy runs the built binary as the named agent, with standard input, and returns its output.
type runSfy func(agent, stdin string, args ...string) (string, error)

// withoutSfyVars drops every SFY_ variable, so a session that runs the test does not leak its identity into the sfy processes.
func withoutSfyVars(env []string) []string {
	var out []string
	for _, kv := range env {
		if !strings.HasPrefix(kv, "SFY_") {
			out = append(out, kv)
		}
	}
	return out
}

// newRig builds the binary and prepares a private home and a private tmux server.
// It skips the test when tmux is missing.
func newRig(t *testing.T) (home string, sfy runSfy) {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not on PATH")
	}
	// macOS limits a socket path to 104 bytes, so use TMPDIR only when it leaves room for the tmux socket name.
	base := os.TempDir()
	if len(base) > 40 {
		base = "/tmp"
	}
	sockDir, err := os.MkdirTemp(base, "fx")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	// A private socket folder keeps tmux off the shared /tmp, which a sandbox may forbid writing.
	t.Setenv("TMUX_TMPDIR", sockDir)
	skipIfTmuxCannotStartPane(t)
	tmp, err := os.MkdirTemp("", "fe")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	home = filepath.Join(tmp, "h")
	binDir := filepath.Join(tmp, "b")
	fakeDir := filepath.Join(tmp, "f")
	for _, d := range []string{home, binDir, fakeDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(binDir, "sfy")
	if out, err := exec.CommandContext(context.Background(), "go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	// The sandbox preflight looks for bwrap and socat and runs bwrap once, so fakes keep the test independent of the machine.
	for name, script := range map[string]string{"claude": fakeClaude, "bwrap": "#!/bin/sh\nexit 0\n", "socat": "#!/bin/sh\nexit 0\n"} {
		if err := os.WriteFile(filepath.Join(fakeDir, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	// A socket path in the command, and not TMUX_TMPDIR, keeps every tmux call on the private server.
	// The sfy process runs inside tmux and does not pass TMUX_TMPDIR on, so its calls would use the default folder.
	sock := filepath.Join(sockDir, "s")
	// The -f /dev/null option keeps the operator's tmux.conf from loading.
	tm := "tmux -f /dev/null -S " + sock
	config := `multiplexer = "tmuxtest"
pass_env = ["GH_TOKEN"]
[multiplexers.tmuxtest]
start = "` + tm + ` new-session -d -s {name} -c {dir} -- {command}"
send = "` + tm + ` send-keys -t ={name}: -l -- {text} && ` + tm + ` send-keys -t ={name}: Enter"
alive = "` + tm + ` has-session -t ={name}"
stop = "` + tm + ` kill-session -t ={name}"
capture = "` + tm + ` capture-pane -p -t ={name}:"
`
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	// Only the private tmux server dies here. The operator's own server is never touched.
	t.Cleanup(func() {
		_ = exec.CommandContext(context.Background(), "tmux", "-S", sock, "kill-server").Run()
	})

	// A private HOME keeps the sfy processes from reading the config.d overrides of the user's own ~/.sfy.
	// An empty CLAUDE_CONFIG_DIR keeps a worker start from marking trust in the user's own Claude Code config.
	userHome := filepath.Join(tmp, "u")
	if err := os.MkdirAll(userHome, 0o700); err != nil {
		t.Fatal(err)
	}
	env := append(withoutSfyVars(os.Environ()),
		"HOME="+userHome, "SFY_HOME="+home, "TMUX=", "CLAUDE_CONFIG_DIR=", "GH_TOKEN="+fakeGHToken,
		"PATH="+fakeDir+string(os.PathListSeparator)+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
	)
	return home, func(agent, stdin string, args ...string) (string, error) {
		cmd := exec.CommandContext(context.Background(), bin, args...)
		cmd.Env = append(append([]string{}, env...), "SFY_AGENT="+agent)
		// The test process is no child of a session, so it sends SFY_TOKEN, as a session that an older sfy started does.
		if agent != "" {
			cmd.Env = append(cmd.Env, "SFY_TOKEN="+identity.Folder{Home: home}.Token(agent))
		}
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
}

// fakeGHToken stands for a secret that pass_env gives to workers and reviewers through the env file.
const fakeGHToken = "fake-gh-token-7c1e"

// longPrompt is the size of the text that the test adds to each agent's prompt.
// tmux refuses a command of 16384 bytes or more, so this prompt only fits through a launch script.
const longPrompt = 25*1024 + 1

func TestOneTaskReachesDoneThroughTheLoop(t *testing.T) {
	start := time.Now()
	home, sfy := newRig(t)
	addLongPrompts(t, home)
	addPidPrefix(t, home)

	if out, err := sfy("", ""); err != nil {
		t.Fatalf("start: %v\n%s", err, out)
	}
	if out, err := sfy("", ""); err != nil || !strings.Contains(out, "The lead already runs and was shown.") {
		t.Fatalf("second start: %v\n%s", err, out)
	}
	task := "# Write a note\n\n## Description\n\nWrite one line.\n\n## Goal\n\nA note exists.\n"
	if out, err := sfy("", task, "task", "new", "-"); err != nil {
		t.Fatalf("task new: %v\n%s", err, out)
	}
	if out, err := sfy("lead", "", "task", "queue", "t1"); err != nil {
		t.Fatalf("task queue: %v\n%s", err, out)
	}

	var shown string
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		shown, _ = sfy("", "", "task", "show", "t1")
		if strings.Contains(shown, "State: approved\n") && strings.Contains(shown, "## Verdict, round 1: pass") {
			if out, err := sfy("lead", "", "task", "complete", "t1"); err != nil {
				t.Fatalf("task complete: %v\n%s", err, out)
			}
			if shown, _ = sfy("", "", "task", "show", "t1"); !strings.Contains(shown, "State: done\n") {
				t.Fatalf("task t1 is not done after complete:\n%s", shown)
			}
			t.Logf("loop finished in %s", time.Since(start))
			if _, err := os.Stat(filepath.Join(home, "sfy.log")); err != nil {
				t.Errorf("sfy.log: %v", err)
			}
			checkNoTokenInSessions(t, home, "lead", "worker-t1", "review-t1-1")
			checkGHTokenInSessions(t, home, "worker-t1", "review-t1-1")
			checkPrefixKeptThePid(t, home, "worker-t1", "review-t1-1")
			checkOwnTempFolders(t, home, "worker-t1", "review-t1-1")
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	status, _ := sfy("", "", "status")
	log, _ := os.ReadFile(filepath.Join(home, "sfy.log"))
	t.Fatalf("task t1 did not finish in 30 seconds.\ntask show:\n%s\nstatus:\n%s\nsfy.log:\n%s", shown, status, log)
}

func TestUpAndRestartFailWhenTheLeadDoesNotStart(t *testing.T) {
	home, sfy := newRig(t)
	if err := os.WriteFile(filepath.Join(home, "lead-exits"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{nil, {"restart"}} {
		out, err := sfy("", "", args...)

		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(out, "the lead did not start") {
			t.Fatalf("sfy %v: %v\n%s", args, err, out)
		}
		if status, err := sfy("", "", "status"); err != nil {
			t.Fatalf("sfy %v left no sfy process: %v\n%s", args, err, status)
		}
	}
}

func TestUpPrintsTheTerminalOfALeadThatDidNotStart(t *testing.T) {
	home, sfy := newRig(t)
	if err := os.WriteFile(filepath.Join(home, "lead-prints"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	out, err := sfy("", "")

	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("sfy: %v\n%s", err, out)
	}
	pane := strings.Index(out, "  | Invalid API key. Run /login\n")
	failed := strings.Index(out, "the lead did not start")
	if pane < 0 || failed < pane {
		t.Fatalf("the output lacks the lead's line before the error:\n%s", out)
	}
}

// addLongPrompts adds longPrompt bytes to the prompts of the lead, the worker, and the reviewer.
func addLongPrompts(t *testing.T, home string) {
	t.Helper()
	addition := strings.Repeat("x", longPrompt) + "\n"
	for _, kind := range []string{"lead", "worker", "reviewer"} {
		dir := filepath.Join(home, "prompts", kind+".d")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "long.md"), []byte(addition), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// addPidPrefix sets agent_prefix to a script that appends its own pid to prefix-pids in the factory folder and then execs its arguments.
// The probe and each worker or reviewer start add one line, and checkPrefixKeptThePid reads them.
func addPidPrefix(t *testing.T, home string) {
	t.Helper()
	script := filepath.Join(home, "pid-prefix")
	body := "#!/bin/sh\necho $$ >> \"$(dirname \"$0\")/prefix-pids\"\nexec \"$@\"\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "config.d"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.d", "50-prefix.toml"), []byte("agent_prefix = [\""+script+"\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// checkPrefixKeptThePid fails the test when the pid in a session's process record is not a pid that the prefix script wrote.
// A match shows that the prefix ran and that the agent kept the prefix's process.
func checkPrefixKeptThePid(t *testing.T, home string, names ...string) {
	t.Helper()
	// A missing file or record gives no pid, so the check below fails and names both.
	pids, _ := os.ReadFile(filepath.Join(home, "prefix-pids"))
	for _, name := range names {
		r, _, err := agentproc.Read(filepath.Join(home, "sessions", name, agentproc.ProcessFile))
		if err != nil || !slices.Contains(strings.Fields(string(pids)), strconv.Itoa(r.Pid)) {
			t.Errorf("%s runs as pid %d (%v), but the prefix wrote %q", name, r.Pid, err, pids)
		}
	}
}

// checkNoTokenInSessions fails the test when the environment that a fake agent saw holds SFY_TOKEN or its session's token.
// It also fails when a session's launch script is short, readable by others, or holds the session token or GH_TOKEN's value.
func checkNoTokenInSessions(t *testing.T, home string, names ...string) {
	t.Helper()
	for _, name := range names {
		seen, err := os.ReadFile(filepath.Join(home, "sessions", name, "seen-env"))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		token := identity.Folder{Home: home}.Token(name)
		if token == "" {
			t.Errorf("%s has no token file", name)
		}
		if strings.Contains(string(seen), "SFY_TOKEN=") || (token != "" && strings.Contains(string(seen), token)) {
			t.Errorf("the environment of %s holds a session token", name)
		}
		checkLaunchScript(t, filepath.Join(home, "sessions", name, "launch.sh"), token)
	}
}

// checkGHTokenInSessions fails the test when the environment that a fake agent saw lacks the pass_env value of GH_TOKEN.
// The env file delivers that value, and the launch script must not hold it.
func checkGHTokenInSessions(t *testing.T, home string, names ...string) {
	t.Helper()
	for _, name := range names {
		seen, _ := os.ReadFile(filepath.Join(home, "sessions", name, "seen-env"))
		if !strings.Contains(string(seen), "GH_TOKEN="+fakeGHToken+"\n") {
			t.Errorf("the environment of %s lacks GH_TOKEN", name)
		}
	}
}

// checkOwnTempFolders fails the test when a named session saw no temporary folder of its own, or when the lead saw one.
func checkOwnTempFolders(t *testing.T, home string, names ...string) {
	t.Helper()
	// newRig puts HOME next to the factory folder.
	root := filepath.Join(filepath.Dir(home), "u", ".sfy", "tmp")
	for _, name := range append(names, "lead") {
		seen, _ := os.ReadFile(filepath.Join(home, "sessions", name, "seen-env"))
		env := "\n" + string(seen)
		own := strings.Contains(env, "\nTMPDIR="+root) && strings.Contains(env, "\nCLAUDE_CODE_TMPDIR="+root)
		if own != (name != "lead") {
			t.Errorf("%s has a temporary folder below %s: %v", name, root, own)
		}
	}
}

func checkLaunchScript(t *testing.T, path, token string) {
	t.Helper()
	script, err := os.ReadFile(path)
	if err != nil {
		t.Error(err)
		return
	}
	if len(script) <= longPrompt {
		t.Errorf("%s has %d bytes, want more than %d", path, len(script), longPrompt)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Error(err)
	} else if info.Mode().Perm() != 0o700 {
		t.Errorf("%s has mode %v, want 0700", path, info.Mode().Perm())
	}
	if token != "" && strings.Contains(string(script), token) {
		t.Errorf("%s holds the session token", path)
	}
	if strings.Contains(string(script), fakeGHToken) {
		t.Errorf("%s holds the value of GH_TOKEN", path)
	}
}

// skipIfTmuxCannotStartPane starts a throwaway tmux session and skips the test when tmux cannot fork a pane.
// Any other start failure fails the test.
func skipIfTmuxCannotStartPane(t *testing.T) {
	t.Helper()
	sock := fmt.Sprintf("sfy-probe-%d", rand.Uint32())
	out, err := exec.CommandContext(context.Background(), "tmux", "-f", "/dev/null", "-L", sock, "new-session", "-d", "-s", "probe", "--", "sleep", "5").CombinedOutput()
	_ = exec.CommandContext(context.Background(), "tmux", "-L", sock, "kill-server").Run()
	if err == nil {
		return
	}
	msg := strings.TrimSpace(string(out))
	if tmuxForkBlocked(msg) {
		t.Skipf("tmux cannot start a pane here, for example inside a sandbox: %s", msg)
	}
	t.Fatalf("tmux probe session failed: %v: %s", err, msg)
}

// tmuxForkBlocked reports whether a tmux start error says the system refused to fork a pane.
func tmuxForkBlocked(msg string) bool {
	return strings.Contains(msg, "fork failed") && strings.Contains(msg, "Operation not permitted")
}

func TestTmuxForkBlocked(t *testing.T) {
	cases := map[string]bool{
		"create window failed: fork failed: Operation not permitted": true,
		"create window failed: fork failed: Resource busy":           false,
		"error connecting: Operation not permitted":                  false,
		"": false,
	}
	for msg, want := range cases {
		if got := tmuxForkBlocked(msg); got != want {
			t.Errorf("tmuxForkBlocked(%q) = %v, want %v", msg, got, want)
		}
	}
}
