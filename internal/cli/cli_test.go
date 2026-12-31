package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/server"
	"github.com/JacobJNilsson/simple-factory/internal/session"
	"github.com/JacobJNilsson/simple-factory/internal/store"
)

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestParse(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "t.md")
	if err := os.WriteFile(file, []byte("FILE"), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		args []string
		want protocol.Request
	}{
		{"task new", []string{"task", "new", file}, protocol.Request{Command: "task new", Body: "FILE"}},
		{"task new stdin", []string{"task", "new", "-"}, protocol.Request{Command: "task new", Body: "IN"}},
		{"task list", []string{"task", "list"}, protocol.Request{Command: "task list"}},
		{"task show", []string{"task", "show", "t1"}, protocol.Request{Command: "task show", Args: []string{"t1"}}},
		{"task edit", []string{"task", "edit", "t1", file}, protocol.Request{Command: "task edit", Args: []string{"t1"}, Body: "FILE"}},
		{"task queue", []string{"task", "queue", "t1"}, protocol.Request{Command: "task queue", Args: []string{"t1"}}},
		{"task cancel", []string{"task", "cancel", "t1"}, protocol.Request{Command: "task cancel", Args: []string{"t1"}}},
		{"task archive", []string{"task", "archive", "t1"}, protocol.Request{Command: "task archive", Args: []string{"t1"}}},
		{"task archive done", []string{"task", "archive", "--done"}, protocol.Request{Command: "task archive", Args: []string{"--done"}}},
		{"task remote", []string{"task", "remote", "t1", "/srv/git/r.git"}, protocol.Request{Command: "task remote", Args: []string{"t1", "/srv/git/r.git"}}},
		{"task list archived", []string{"task", "list", "--archived"}, protocol.Request{Command: "task list", Args: []string{"--archived"}}},
		{"task list json", []string{"task", "list", "--json"}, protocol.Request{Command: "task list", JSON: true}},
		{"task list archived json", []string{"task", "list", "--archived", "--json"}, protocol.Request{Command: "task list", Args: []string{"--archived"}, JSON: true}},
		{"task list json archived", []string{"task", "list", "--json", "--archived"}, protocol.Request{Command: "task list", Args: []string{"--archived"}, JSON: true}},
		{"task resume", []string{"task", "resume", "t1"}, protocol.Request{Command: "task resume", Args: []string{"t1"}}},
		{"task feedback", []string{"task", "feedback", "t1", "fix", "it"}, protocol.Request{Command: "task feedback", Args: []string{"t1", "fix", "it"}}},
		{"task complete", []string{"task", "complete", "t1"}, protocol.Request{Command: "task complete", Args: []string{"t1"}}},
		{"send", []string{"send", "worker-t1", "hello", "there"}, protocol.Request{Command: "send", Args: []string{"worker-t1", "hello", "there"}}},
		{"report done", []string{"report", "done", "all", "done"}, protocol.Request{Command: "report done", Args: []string{"all", "done"}}},
		{"report pushed", []string{"report", "pushed", "ok"}, protocol.Request{Command: "report pushed", Args: []string{"ok"}}},
		{"report blocked", []string{"report", "blocked", "stuck"}, protocol.Request{Command: "report blocked", Args: []string{"stuck"}}},
		{"report progress", []string{"report", "progress", "half"}, protocol.Request{Command: "report progress", Args: []string{"half"}}},
		{"verdict stores a path as text", []string{"verdict", "pass", file}, protocol.Request{Command: "verdict pass", Body: file}},
		{"verdict pass words", []string{"verdict", "pass", "looks", "good"}, protocol.Request{Command: "verdict pass", Body: "looks good"}},
		{"verdict fail multi-line", []string{"verdict", "fail", "fix a\n\nfix b"}, protocol.Request{Command: "verdict fail", Body: "fix a\n\nfix b"}},
		{"verdict stdin", []string{"verdict", "pass", "-"}, protocol.Request{Command: "verdict pass", Body: "IN"}},
		{"claim report", []string{"claim", "report", "t1", "r1", "2", "done", "-"}, protocol.Request{Command: "claim report", Args: []string{"t1", "r1", "2", "done"}, Body: "IN"}},
		{"inbox", []string{"inbox"}, protocol.Request{Command: "inbox"}},
		{"escalate", []string{"escalate", "t1", "needs", "you"}, protocol.Request{Command: "escalate", Args: []string{"t1", "needs", "you"}}},
		{"unstick", []string{"unstick", "worker-t1"}, protocol.Request{Command: "unstick", Args: []string{"worker-t1"}}},
		{"status", []string{"status"}, protocol.Request{Command: "status"}},
		{"lead command", []string{"lead", "command", "/effort", "high"}, protocol.Request{Command: "lead command", Args: []string{"/effort", "high"}}},
		{"lead command cancel", []string{"lead", "command", "--cancel"}, protocol.Request{Command: "lead command", Args: []string{"--cancel"}}},
		{"lead interrupt", []string{"lead", "interrupt"}, protocol.Request{Command: "lead interrupt"}},
		{"send a text that starts with a dash", []string{"send", "lead", "- first point"}, protocol.Request{Command: "send", Args: []string{"lead", "- first point"}}},
		{"feedback that starts with two dashes", []string{"task", "feedback", "t1", "-- see below"}, protocol.Request{Command: "task feedback", Args: []string{"t1", "-- see below"}}},
		{"two dashes before a text", []string{"send", "lead", "--", "-x"}, protocol.Request{Command: "send", Args: []string{"lead", "-x"}}},
		{"two dashes before a verdict", []string{"verdict", "fail", "--", "-x"}, protocol.Request{Command: "verdict fail", Body: "-x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parse(tt.args, envOf(nil), strings.NewReader("IN"))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestParseCaller(t *testing.T) {
	env := envOf(map[string]string{"SFY_AGENT": "worker-t1", "SFY_TASK": "t1"})
	got, err := parse([]string{"inbox"}, env, strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	if got.Caller != (protocol.Caller{Agent: "worker-t1", Task: "t1"}) {
		t.Fatalf("caller %+v", got.Caller)
	}
}

func TestParseUnstickNeedsExactlyOneAgent(t *testing.T) {
	for _, args := range [][]string{{"unstick"}, {"unstick", "worker-t1", "extra"}} {
		_, err := parse(args, envOf(nil), strings.NewReader(""))
		var ue *usageError
		if !errors.As(err, &ue) {
			t.Errorf("%v: err = %v, want a usage error", args, err)
		}
	}
}

func TestParseRefusesATextThatStartsWithAnUnknownOption(t *testing.T) {
	for _, args := range [][]string{{"send", "lead", "--all"}, {"report", "done", "-x", "text"}, {"verdict", "pass", "--json"}, {"send", "lead", "--"}} {
		_, err := parse(args, envOf(nil), strings.NewReader(""))

		if ue := (*usageError)(nil); !errors.As(err, &ue) {
			t.Errorf("%v: err = %v, want a usage error", args, err)
		}
	}
}

func TestParseRefusesTheRemovedPushCommand(t *testing.T) {
	_, err := parse([]string{"push"}, envOf(nil), strings.NewReader(""))

	if ue := (*usageError)(nil); !errors.As(err, &ue) {
		t.Errorf("err = %v, want a usage error", err)
	}
}

// The verdict forms are not here. They take text and open no path.
func TestParseRefusesAFilePathFromAWorkerOrReviewer(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "secret")
	for _, agent := range []string{"worker-t1", "review-t1-1"} {
		for _, args := range [][]string{{"task", "new", missing}, {"task", "edit", "t1", missing}} {
			_, err := parse(args, envOf(map[string]string{"SFY_AGENT": agent}), strings.NewReader(""))
			var ue *usageError
			if !errors.As(err, &ue) || !strings.Contains(ue.msg, "standard input") {
				t.Errorf("%s %v: err = %v", agent, args, err)
			}
		}
	}
}

func TestParseGivesTaskShareAbsolutePaths(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	// The working folder may lie behind a link, so the want starts from the folder as the process names it.
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	got, err := parse([]string{"task", "share", "t5", "a.md", "sub/b.md"}, envOf(nil), strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}

	want := protocol.Request{Command: "task share", Args: []string{"t5", filepath.Join(wd, "a.md"), filepath.Join(wd, "sub", "b.md")}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestParseRefusesTaskShareWithNoPath(t *testing.T) {
	_, err := parse([]string{"task", "share", "t5"}, envOf(nil), strings.NewReader(""))

	if ue := (*usageError)(nil); !errors.As(err, &ue) {
		t.Errorf("err = %v, want a usage error", err)
	}
}

func TestParseRefusesTaskShareFromAWorkerOrReviewer(t *testing.T) {
	for _, agent := range []string{"worker-t1", "review-t1-1"} {
		_, err := parse([]string{"task", "share", "t1", "a.md"}, envOf(map[string]string{"SFY_AGENT": agent}), strings.NewReader(""))

		if !errors.Is(err, ErrRestricted) {
			t.Errorf("%s: err = %v, want ErrRestricted", agent, err)
		}
	}
}

func TestParseReadsStdinForAWorkerAndAFileForTheLead(t *testing.T) {
	file := filepath.Join(t.TempDir(), "t.md")
	if err := os.WriteFile(file, []byte("FILE"), 0o600); err != nil {
		t.Fatal(err)
	}
	w, err := parse([]string{"verdict", "pass", "-"}, envOf(map[string]string{"SFY_AGENT": "review-t1-1"}), strings.NewReader("IN"))
	if err != nil || w.Body != "IN" {
		t.Fatalf("reviewer: %+v, %v", w, err)
	}
	m, err := parse([]string{"task", "new", file}, envOf(map[string]string{"SFY_AGENT": "lead"}), strings.NewReader(""))
	if err != nil || m.Body != "FILE" {
		t.Fatalf("lead: %+v, %v", m, err)
	}
}

func TestRunBadForm(t *testing.T) {
	for _, args := range [][]string{nil, {"bogus"}, {"task"}, {"task", "show"}, {"task", "list", "x"}, {"report", "done"}, {"verdict", "maybe", "f"}, {"verdict", "pass"}, {"inbox", "x"}} {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			var out, errb bytes.Buffer
			code := Run(args, envOf(nil), strings.NewReader(""), &out, &errb)
			if code != exitUsage || !strings.Contains(errb.String(), "usage:") {
				t.Errorf("code %d, stderr %q", code, errb.String())
			}
		})
	}
}

func TestTaskNewForAnotherFactoryNamesTheMessageCommand(t *testing.T) {
	var out, errb bytes.Buffer

	code := Run([]string{"task", "new", "--factory", "b", "task.md"}, envOf(nil), strings.NewReader(""), &out, &errb)

	want := "sfy: a lead creates no task in another factory. Run: sfy send <factory>/lead <text>\n"
	if code != exitFailed || errb.String() != want {
		t.Errorf("code %d, stderr %q, want %q", code, errb.String(), want)
	}
}

// quietLauncher accepts every call and starts nothing.
type quietLauncher struct{}

func (quietLauncher) Start(session.Spec) error    { return nil }
func (quietLauncher) Resumes(session.Spec) bool   { return false }
func (quietLauncher) Send(string, string) error   { return nil }
func (quietLauncher) Alive(string) (bool, error)  { return true, nil }
func (quietLauncher) Ready(string) bool           { return true }
func (quietLauncher) Stop(string) error           { return nil }
func (quietLauncher) Notify(string, string) error { return nil }
func (quietLauncher) Escape(string) error         { return nil }
func (quietLauncher) RefusedCommand(string) bool  { return false }

type fixedClock struct{}

func (fixedClock) Now() time.Time { return time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC) }

// liveServer starts a real server and returns the environment of a client that talks to it.
func liveServer(t *testing.T) func(string) string {
	t.Helper()
	return liveServerWith(t, quietLauncher{}, nil)
}

// repoWorkspaces names every repo as its own folder. It supports no other call.
type repoWorkspaces struct{ engine.Workspaces }

func (repoWorkspaces) RepoFolder(repo string) string { return repo }

func liveServerWith(t *testing.T, l engine.Launcher, ws engine.Workspaces) func(string) string {
	t.Helper()
	home, err := os.MkdirTemp("", "fc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	eng := engine.New(store.Files(t.TempDir()), l, nil, ws, config.Config{}, fixedClock{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	lock, err := server.Lock(home)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		done <- server.Serve(ctx, lock, filepath.Join(home, "sfy.sock"), eng, time.Hour, io.Discard, "")
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
		_ = lock.Close()
	})
	env := envOf(map[string]string{"SFY_HOME": home})
	for i := 0; i < 1000; i++ {
		if _, err := server.Call(filepath.Join(home, "sfy.sock"), protocol.Request{Command: "status"}); err == nil {
			return env
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("server did not start")
	return nil
}

func TestRunPrintsAnswerText(t *testing.T) {
	env := liveServer(t)
	var out, errb bytes.Buffer
	code := Run([]string{"task", "new", "-"}, env, strings.NewReader("# Title\n\n## Description\n\nDo it.\n\n## Goal\n\nDone.\n"), &out, &errb)
	if code != exitOK || strings.TrimSpace(out.String()) == "" || errb.Len() != 0 {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out.String(), errb.String())
	}
}

func TestStatusShowsTheLabelInTheHeader(t *testing.T) {
	env := liveServer(t)
	if err := os.WriteFile(filepath.Join(env("SFY_HOME"), "label"), []byte("Client work\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer

	code := Run([]string{"status"}, env, strings.NewReader(""), &out, &errb)

	if code != exitOK || !strings.Contains(out.String(), ", shown as Client work (") {
		t.Errorf("code %d, stdout %q, stderr %q, want the label in the header", code, out.String(), errb.String())
	}
}

func TestRunPrintsTheWarningOfAnAnswerOnStderr(t *testing.T) {
	env := liveServer(t)
	var out, errb bytes.Buffer

	code := Run([]string{"send", "main", "x"}, env, strings.NewReader(""), &out, &errb)

	if code != exitOK || out.Len() != 0 || errb.String() != "sfy: main is now lead. Run: sfy send lead <text>.\n" {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out.String(), errb.String())
	}
}

func TestRunExitsThreeForAnAnswerThatAsksForAResend(t *testing.T) {
	home, err := os.MkdirTemp("", "fc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", filepath.Join(home, "sfy.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = bufio.NewReader(conn).ReadString('\n')
		_ = json.NewEncoder(conn).Encode(protocol.Answer{Error: "disk full", Retry: true})
	}()
	var out, errb bytes.Buffer

	code := Run([]string{"claim", "report", "t1", "r1", "1", "done", "-"}, envOf(map[string]string{"SFY_HOME": home}), strings.NewReader("Done"), &out, &errb)

	if code != exitNotRunning || errb.String() != "disk full\n" {
		t.Fatalf("code %d, stderr %q", code, errb.String())
	}
}

func TestRunDialsTheReportSocketAndSendsNoToken(t *testing.T) {
	dir, err := os.MkdirTemp("", "fc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "r.sock")
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	got := make(chan protocol.Request, 1)
	go func() {
		defer close(got)
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		var req protocol.Request
		_ = json.NewDecoder(conn).Decode(&req)
		_ = json.NewEncoder(conn).Encode(protocol.Answer{OK: true})
		got <- req
	}()
	env := envOf(map[string]string{"SFY_HOME": t.TempDir(), "SFY_AGENT": "worker-t1", "SFY_TOKEN": "secret", protocol.ReportSocketEnv: socket})
	var out, errb bytes.Buffer

	code := Run([]string{"report", "done", "Done"}, env, strings.NewReader(""), &out, &errb)

	if code != exitOK {
		t.Fatalf("code %d, stderr %q", code, errb.String())
	}
	if req := <-got; req.Command != "report done" || req.Caller.Token != "" {
		t.Errorf("request %+v, want report done with no token", req)
	}
}

func TestRunPrintsAnswerError(t *testing.T) {
	env := liveServer(t)
	var out, errb bytes.Buffer
	code := Run([]string{"task", "show", "t99"}, env, strings.NewReader(""), &out, &errb)
	if code != exitFailed || !strings.Contains(errb.String(), "t99") || out.Len() != 0 {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out.String(), errb.String())
	}
}

func TestRunNotRunning(t *testing.T) {
	home, err := os.MkdirTemp("", "fc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	var out, errb bytes.Buffer
	code := Run([]string{"status"}, envOf(map[string]string{"SFY_HOME": home}), strings.NewReader(""), &out, &errb)
	if code != exitNotRunning {
		t.Fatalf("code %d, stderr %q", code, errb.String())
	}
}

// noSocket returns an env with a temp SFY_HOME that holds no socket, a temp HOME, and the given variables.
func noSocket(t *testing.T, vars map[string]string) func(string) string {
	t.Helper()
	home, err := os.MkdirTemp("", "fc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	m := map[string]string{"SFY_HOME": home, "HOME": t.TempDir()}
	for k, v := range vars {
		m[k] = v
	}
	return envOf(m)
}

func TestRunInASessionExplainsASocketItCannotReach(t *testing.T) {
	env := noSocket(t, map[string]string{"SFY_AGENT": "worker-t1", "SFY_TASK": "t1"})
	var out, errb bytes.Buffer

	code := Run([]string{"report", "blocked", "x"}, env, strings.NewReader(""), &out, &errb)

	lines := strings.Split(strings.TrimRight(errb.String(), "\n"), "\n")
	if code != exitNotRunning || len(lines) != 2 || !strings.HasPrefix(lines[0], "sfy:") || lines[1] != sandboxHint {
		t.Fatalf("code %d, stderr %q", code, errb.String())
	}
}

func TestRunOutsideASessionGivesNoSandboxHint(t *testing.T) {
	var out, errb bytes.Buffer

	Run([]string{"status"}, noSocket(t, nil), strings.NewReader(""), &out, &errb)

	if strings.Contains(errb.String(), "outside the sandbox") {
		t.Fatalf("stderr %q", errb.String())
	}
}

func TestAHookGivesNoSandboxHint(t *testing.T) {
	env := noSocket(t, map[string]string{"SFY_AGENT": "worker-t1", "SFY_TASK": "t1"})
	var out, errb bytes.Buffer

	Run([]string{"hook", "turn-ended"}, env, strings.NewReader("{}"), &out, &errb)

	if strings.Contains(errb.String(), "outside the sandbox") {
		t.Fatalf("stderr %q", errb.String())
	}
}

func TestDialFailedIsFalseForAnAnswerError(t *testing.T) {
	read := fmt.Errorf("read answer: %w", &net.OpError{Op: "read", Err: errors.New("reset")})
	dial := &net.OpError{Op: "dial", Err: errors.New("operation not permitted")}

	if dialFailed(read) || !dialFailed(dial) {
		t.Fatalf("read %v, dial %v", dialFailed(read), dialFailed(dial))
	}
}

func TestRunMissingFile(t *testing.T) {
	var out, errb bytes.Buffer
	code := Run([]string{"task", "new", "/nonexistent/file"}, envOf(nil), strings.NewReader(""), &out, &errb)
	if code != exitFailed {
		t.Fatalf("code %d", code)
	}
}

// escalatedTask starts a server with one escalated task and returns a function that runs sfy as a caller.
func escalatedTask(t *testing.T) func(agent, task string, args ...string) (int, string) {
	t.Helper()
	home := liveServer(t)
	run := func(agent, task string, args ...string) (int, string) {
		env := func(k string) string {
			switch k {
			case "SFY_AGENT":
				return agent
			case "SFY_TASK":
				return task
			}
			return home(k)
		}
		var out, errb bytes.Buffer
		code := Run(args, env, strings.NewReader("# Title\n\n## Description\n\nDo it.\n\n## Goal\n\nDone.\n"), &out, &errb)
		return code, errb.String()
	}
	if code, msg := run("lead", "", "task", "new", "-"); code != exitOK {
		t.Fatalf("task new: %d %s", code, msg)
	}
	if code, msg := run("lead", "", "escalate", "t1", "why"); code != exitOK {
		t.Fatalf("escalate: %d %s", code, msg)
	}
	return run
}

func TestRunResumeSucceedsForTheOperator(t *testing.T) {
	run := escalatedTask(t)
	if code, msg := run("", "", "task", "resume", "t1"); code != exitOK {
		t.Fatalf("code %d, stderr %s", code, msg)
	}
}

func TestRunResumeIsRefusedForAWorker(t *testing.T) {
	run := escalatedTask(t)
	code, msg := run("worker-t1", "t1", "task", "resume", "t1")
	if code != exitFailed || !strings.Contains(msg, "not for a worker") {
		t.Fatalf("code %d, stderr %q", code, msg)
	}
}

func TestTaskNewWithARepoPrintsOnlyTheId(t *testing.T) {
	env := liveServerWith(t, quietLauncher{}, repoWorkspaces{})
	var out, errb bytes.Buffer
	body := "# Title\n\n## Description\n\nDo it.\n\n## Goal\n\nDone.\n\n## Repo\n\n/some/repo\n"
	code := Run([]string{"task", "new", "-"}, env, strings.NewReader(body), &out, &errb)
	if code != exitOK || out.String() != "t1\n" || errb.String() != "" {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out.String(), errb.String())
	}
}
