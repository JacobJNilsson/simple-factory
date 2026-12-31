package up

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine/delivery"
	"github.com/JacobJNilsson/simple-factory/internal/envrun/envruntest"
	"github.com/JacobJNilsson/simple-factory/internal/launcher"
	"github.com/JacobJNilsson/simple-factory/internal/lead"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/registration"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

// fakeMux is one multiplexer for both the sfy process and the agent sessions.
type fakeMux struct {
	alive map[string]bool
	// serveAnswers makes the socket answer once the sfy session starts.
	serveAnswers bool
	// sessionsDie makes a started session end at once.
	sessionsDie bool
	answering   bool
	checks      int
	// answerAfter makes the socket answer after that many checks, when it is above zero.
	answerAfter int
	starts      [][]string
	// sends lists each Send as a name and its text.
	sends [][2]string
	// stops lists the sessions that Stop ended. stubborn makes the socket answer after the sfy session stops.
	stops    []string
	stubborn bool
	// shownLead lists the sessions that ShowLead showed.
	shownLead []string
	// onShowLead runs inside ShowLead, and showLeadErr is what ShowLead returns.
	onShowLead  func()
	showLeadErr error
}

func (m *fakeMux) probe() bool {
	m.checks++
	return m.answering || (m.answerAfter > 0 && m.checks > m.answerAfter)
}

func (m *fakeMux) Start(name, dir string, command []string) error {
	m.starts = append(m.starts, append([]string{name, dir}, command...))
	m.alive[name] = !m.sessionsDie
	if name == "sfy" && m.serveAnswers {
		m.answering = true
	}
	return nil
}
func (m *fakeMux) Send(name, text string) error {
	m.sends = append(m.sends, [2]string{name, text})
	return nil
}
func (m *fakeMux) Alive(n string) (bool, error) { return m.alive[n], nil }
func (m *fakeMux) Stop(name string) error {
	m.stops = append(m.stops, name)
	if name == "sfy" && !m.stubborn {
		m.answering = false
	}
	m.alive[name] = false
	return nil
}
func (m *fakeMux) Notify(string, string) error { return nil }
func (m *fakeMux) Show(string) error           { return nil }
func (m *fakeMux) Escape(string) error         { return nil }
func (m *fakeMux) Capture(string) (string, error) {
	return "", nil
}
func (m *fakeMux) ShowLead(name string) error {
	m.shownLead = append(m.shownLead, name)
	if m.onShowLead != nil {
		m.onShowLead()
	}
	return m.showLeadErr
}

// fakeLauncher records the lead's spec and marks its session alive.
type fakeLauncher struct {
	*fakeMux
	// Channel stays nil, because no test of this package delivers a note through the fake.
	delivery.Channel
	specs []session.Spec
	err   error
	// warning is what TrustWarning returns, and trustAsked lists the folders it was asked about.
	warning    string
	trustAsked []string
	// resumes is what StartLead reports.
	resumes bool
	// commands lists the specs that LeadCommand received.
	commands []session.Spec
}

func (l *fakeLauncher) TrustWarning(dir string) string {
	l.trustAsked = append(l.trustAsked, dir)
	return l.warning
}

func (l *fakeLauncher) Rules(string) map[string]string {
	return map[string]string{"delivery": " by the adapter"}
}
func (l *fakeLauncher) RefusedCommand(string) bool  { return false }
func (l *fakeLauncher) Resumes(session.Spec) bool   { return false }
func (l *fakeLauncher) Preflight(_, _ string) error { return nil }
func (l *fakeLauncher) Ready(string) bool           { return false }

func (l *fakeLauncher) Start(s session.Spec) error {
	_, err := l.StartLead(s)
	return err
}

// StartLead records the spec and reports l.resumes as the outcome.
func (l *fakeLauncher) StartLead(s session.Spec) (bool, error) {
	if l.err != nil {
		return false, l.err
	}
	l.specs = append(l.specs, s)
	l.alive[s.Name] = true
	return l.resumes, nil
}

// LeadCommand records the spec and returns a fixed argv.
func (l *fakeLauncher) LeadCommand(s session.Spec) ([]string, bool, error) {
	if l.err != nil {
		return nil, false, l.err
	}
	l.commands = append(l.commands, s)
	return []string{"/bin/sfy", "run", "env-file", "--", "claude"}, l.resumes, nil
}

type rig struct {
	// calls lists the requests that the options sent to the sfy process. callErr makes the call fail, and callText is the answer text.
	calls    []protocol.Request
	callErr  error
	callText string
	m        *fakeMux
	l        *fakeLauncher
	o        options
	out      *bytes.Buffer
	err      *bytes.Buffer
}

func newRig(t *testing.T) *rig {
	t.Helper()
	m := &fakeMux{alive: map[string]bool{}, serveAnswers: true}
	l := &fakeLauncher{fakeMux: m}
	out := &bytes.Buffer{}
	errb := &bytes.Buffer{}
	home := t.TempDir()
	r := &rig{m: m, l: l, out: out, err: errb, o: options{
		home: home, layers: []string{home}, config: config.Config{Models: config.Models{Lead: "opus"}},
		bin: "/bin/sfy", environ: []string{"PATH=/usr/bin"},
		mux: m, launcher: l, answers: m.probe,
		wait: time.Second, poll: time.Millisecond, out: out, warn: errb,
	}}
	r.o.call = func(req protocol.Request) (protocol.Answer, error) {
		r.calls = append(r.calls, req)
		return protocol.Answer{OK: r.callErr == nil, Text: r.callText}, r.callErr
	}
	return r
}

func TestUpStartsServeAndLead(t *testing.T) {
	r := newRig(t)
	if err := run(r.o); err != nil {
		t.Fatal(err)
	}
	if len(r.m.starts) != 1 || r.m.starts[0][0] != "sfy" || r.m.starts[0][1] != r.o.home {
		t.Fatalf("serve starts: %v", r.m.starts)
	}
	if got := strings.Join(r.m.starts[0][2:], " "); !strings.HasPrefix(got, "/bin/sfy run -i ") || !strings.HasSuffix(got, " -- /bin/sfy serve") {
		t.Errorf("serve command: %q", got)
	}
	if len(r.l.specs) != 1 {
		t.Fatalf("lead starts: %v", r.l.specs)
	}
	m := r.l.specs[0]
	if m.Name != "lead" || m.Kind != "lead" || m.Dir != r.o.home || m.Model != "opus" || !strings.Contains(m.Prompt, r.o.home) {
		t.Errorf("lead spec: %+v", m)
	}
	info, err := os.Stat(filepath.Join(r.o.home, "notes.md"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("notes.md: %v %v", info, err)
	}
	if !strings.Contains(r.out.String(), "Started") {
		t.Errorf("output: %q", r.out.String())
	}
}

func TestUpReportsANewConversationAndGivesTheResumeNote(t *testing.T) {
	r := newRig(t)
	if err := run(r.o); err != nil {
		t.Fatal(err)
	}
	if want := "Started the sfy process and the lead (new conversation).\n"; r.out.String() != want {
		t.Errorf("output %q, want %q", r.out.String(), want)
	}
	note := r.l.specs[0].ResumePrompt
	if !strings.Contains(note, "sfy started again") || !strings.Contains(note, r.o.home) {
		t.Errorf("resume prompt %q", note)
	}
}

func TestUpCreatesNoNotesFileWhenALayerReplacesTheLeadMemoryPart(t *testing.T) {
	r := newRig(t)
	writeTestFile(t, filepath.Join(r.o.home, "prompts", "lead-memory.md"), "Keep your memory in the canvas.\n")

	if err := run(r.o); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(r.o.home, "notes.md")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("notes.md exists or fails to stat: %v", err)
	}
}

func TestUpReportsAResumedConversation(t *testing.T) {
	r := newRig(t)
	r.m.alive["sfy"] = true
	r.m.answering = true
	r.l.resumes = true
	if err := run(r.o); err != nil {
		t.Fatal(err)
	}
	if want := "Started the lead (resumed conversation).\n"; r.out.String() != want {
		t.Errorf("output %q, want %q", r.out.String(), want)
	}
}

func TestSecondUpStartsNothing(t *testing.T) {
	r := newRig(t)
	if err := run(r.o); err != nil {
		t.Fatal(err)
	}
	r.out.Reset()
	r.calls = nil
	if err := run(r.o); err != nil {
		t.Fatal(err)
	}
	if len(r.m.starts) != 1 || len(r.l.specs) != 1 {
		t.Errorf("second run started more: %v %v", r.m.starts, r.l.specs)
	}
	if r.out.String() != "The lead already runs and was shown.\n" {
		t.Errorf("output: %q", r.out.String())
	}
	if !reflect.DeepEqual(r.m.shownLead, []string{"lead"}) {
		t.Errorf("shown %v, want the lead once", r.m.shownLead)
	}
	if len(r.calls) != 0 {
		t.Errorf("requests %+v, want no note while the sfy process runs", r.calls)
	}
}

// After sfy down the lead still runs, so the next sfy up starts only the sfy process and tells the lead.
func TestUpWithServeStartedAndLeadRunningNotesTheLead(t *testing.T) {
	for _, tc := range []struct {
		name       string
		registered bool
		want       string
	}{
		{name: "lead that sfy started", registered: false, want: "Started the sfy process.\nThe lead already runs and was shown.\nTold the lead.\n"},
		{name: "registered lead", registered: true, want: "Started the sfy process.\nThe registered lead already runs.\nTold the lead.\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.m.alive["lead"] = true
			if _, err := lead.RecordPrompt(r.o.home, r.o.launcher.Rules, r.o.layers, r.o.config.QuickList); err != nil {
				t.Fatal(err)
			}
			if tc.registered {
				if err := registration.Write(r.o.home, registration.Record{ID: "s-main"}); err != nil {
					t.Fatal(err)
				}
			}

			if err := run(r.o); err != nil {
				t.Fatal(err)
			}

			if len(r.l.specs) != 0 || len(r.l.commands) != 0 {
				t.Errorf("up started a lead: %v %v", r.l.specs, r.l.commands)
			}
			if want := []protocol.Request{noteRequest("sfy restarted.")}; !reflect.DeepEqual(r.calls, want) {
				t.Errorf("requests %+v, want %+v", r.calls, want)
			}
			if r.out.String() != tc.want {
				t.Errorf("output %q, want %q", r.out.String(), tc.want)
			}
		})
	}
}

func TestUpWithServeStartedAndLeadGoneStartsTheLeadWithoutANote(t *testing.T) {
	r := newRig(t)
	r.l.resumes = true

	if err := run(r.o); err != nil {
		t.Fatal(err)
	}

	if want := []protocol.Request{{Command: "starting"}}; len(r.l.specs) != 1 || !reflect.DeepEqual(r.calls, want) {
		t.Errorf("lead starts %v, requests %+v, want one start and no note", r.l.specs, r.calls)
	}
	if want := "Started the sfy process and the lead (resumed conversation).\n"; r.out.String() != want {
		t.Errorf("output %q, want %q", r.out.String(), want)
	}
}

func TestUpStartsTheLeadWhenTheSfyProcessDoesNotHearOfIt(t *testing.T) {
	r := newRig(t)
	r.callErr = errors.New("unknown command")

	err := run(r.o)

	want := "sfy: warning: the sfy process did not hear that the lead starts: unknown command\n"
	if err != nil || len(r.l.specs) != 1 || r.err.String() != want {
		t.Errorf("err %v, lead starts %v, stderr %q", err, r.l.specs, r.err.String())
	}
}

func TestUpDoesNotShowANewLeadTwice(t *testing.T) {
	r := newRig(t)
	if err := run(r.o); err != nil {
		t.Fatal(err)
	}
	if len(r.m.shownLead) != 0 {
		t.Errorf("up showed a lead that the launcher already showed: %v", r.m.shownLead)
	}
}

func TestUpCreatesAMissingHome(t *testing.T) {
	r := newRig(t)
	r.o.home = filepath.Join(r.o.home, "new", "home")
	if err := run(r.o); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(r.o.home, "notes.md")); err != nil {
		t.Error(err)
	}
}

func TestUpKeepsExistingNotes(t *testing.T) {
	r := newRig(t)
	path := filepath.Join(r.o.home, "notes.md")
	if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(r.o); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "keep" {
		t.Errorf("notes.md is %q", b)
	}
}

func TestUpRestartsOnlyDeadLead(t *testing.T) {
	r := newRig(t)
	r.m.answering = true
	if err := run(r.o); err != nil {
		t.Fatal(err)
	}
	if len(r.m.starts) != 0 || len(r.l.specs) != 1 {
		t.Errorf("starts: %v %v", r.m.starts, r.l.specs)
	}
}

func TestUpWaitsForSocket(t *testing.T) {
	r := newRig(t)
	r.m.serveAnswers = false
	r.m.answerAfter = 3
	if err := run(r.o); err != nil {
		t.Fatal(err)
	}
	if r.m.checks < 4 {
		t.Errorf("checked %d times", r.m.checks)
	}
}

func TestUpFailsWhenSocketNeverAnswers(t *testing.T) {
	r := newRig(t)
	r.m.serveAnswers = false
	r.o.wait = 20 * time.Millisecond
	if err := run(r.o); !errors.Is(err, ErrNotAnswering) {
		t.Fatalf("err = %v", err)
	}
	if len(r.l.specs) != 0 {
		t.Error("the lead started without a sfy process")
	}
}

func TestUpFailsAtOnceWhenServeExits(t *testing.T) {
	r := newRig(t)
	r.m.serveAnswers = false
	r.m.sessionsDie = true
	r.o.wait = time.Minute
	start := time.Now()
	if err := run(r.o); !errors.Is(err, ErrServeExited) {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Error("up waited for the full time")
	}
}

// A prompt that sfy cannot record is no failed start of the lead, so its error does not say that the lead failed.
func TestUpReturnsAFailedPromptRecordAsItIs(t *testing.T) {
	r := newRig(t)
	path := lead.PromptPath(r.o.home)
	err := os.Mkdir(path, 0o700)
	if err != nil {
		t.Fatalf("Mkdir: %s", err)
	}

	err = run(r.o)

	want := "read " + path + ": is a directory"
	if err == nil || err.Error() != want {
		t.Fatalf("run: err = %v, want %q", err, want)
	}
}

func TestUpAndRestartKeepTheSfyProcessWhenTheLeadDoesNotStart(t *testing.T) {
	for name, command := range map[string]func(options) error{"up": run, "restart": restart} {
		r := newRig(t)
		cause := &launcher.LeadStartError{Why: "its session ended before its SessionStart hook ran"}
		r.l.err = cause

		err := command(r.o)

		var mf *leadFailedError
		if !errors.As(err, &mf) || !errors.Is(err, cause) {
			t.Fatalf("%s: err = %v", name, err)
		}
		if !r.m.alive["sfy"] || len(r.m.stops) != 0 {
			t.Errorf("%s: sfy process alive %v, stops %v", name, r.m.alive["sfy"], r.m.stops)
		}
		if strings.Contains(r.out.String(), "lead") {
			t.Errorf("%s: output %q reports the lead", name, r.out.String())
		}
	}
}

// main prints the returned error after the command returns, so the pane on stderr comes before it.
func TestUpAndRestartPrintThePaneOfAFailedLeadBeforeTheError(t *testing.T) {
	for _, c := range []struct {
		name     string
		failed   *launcher.LeadStartError
		wantWarn string
	}{
		{"a pane with text", &launcher.LeadStartError{Why: "x", Pane: "Log in first\nPress Enter"},
			"Last lines of the lead's terminal:\n  | Log in first\n  | Press Enter\n"},
		{"an empty pane", &launcher.LeadStartError{Why: "x", PaneNote: "the template set has no capture template"},
			"No terminal output: the template set has no capture template.\n"},
	} {
		for command, call := range map[string]func(options) error{"up": run, "restart": restart} {
			r := newRig(t)
			r.l.err = c.failed

			err := call(r.o)

			if !errors.Is(err, c.failed) || r.err.String() != c.wantWarn {
				t.Errorf("%s, %s: err %v, stderr %q, want %q", c.name, command, err, r.err.String(), c.wantWarn)
			}
		}
	}
}

func TestServeEnvPassesOnlyTheAllowlist(t *testing.T) {
	environ := []string{
		"PATH=/usr/bin", "HOME=/h", "USER=u", "TMPDIR=/t", "SECRET=x", "AWS_KEY=y",
		"ANTHROPIC_API_KEY=k", "CLAUDE_CONFIG_DIR=/c", "https_proxy=p", "NO_PROXY=n", "HTTP_PROXY=",
		"SFY_HOME=/other", "LANG=C.UTF-8", "LC_ALL=C", "SHELL=/bin/sh", "LOGNAME=u",
		"SSH_AUTH_SOCK=/s", "GH_TOKEN=g", "GITHUB_TOKEN=h", "XDG_CONFIG_HOME=/x",
		"GOCACHE=/cache", "GIT_CONFIG_GLOBAL=/gitconfig", "GIT_DIR=/d", "FOO=f",
		"TMUX_TMPDIR=/tm", "SFY_CODEX_HOME=/cx",
	}
	// A TMUX_TMPDIR would move the tmux calls of the sfy process, so it arrives under another name.
	copies := []string{"SFY_TMUX_TMPDIR=/tm", "SFY_CODEX_HOME=/cx"}
	allowed := []string{
		"SFY_HOME=/home", "PATH=/usr/bin", "HOME=/h", "USER=u", "TMPDIR=/t",
		"ANTHROPIC_API_KEY=k", "CLAUDE_CONFIG_DIR=/c", "https_proxy=p", "NO_PROXY=n",
		"LANG=C.UTF-8", "LC_ALL=C", "SHELL=/bin/sh", "LOGNAME=u",
		"SSH_AUTH_SOCK=/s", "GH_TOKEN=g", "GITHUB_TOKEN=h", "XDG_CONFIG_HOME=/x",
	}
	tests := []struct {
		name          string
		passEnv, want []string
	}{
		{"no pass_env", nil, slices.Concat(allowed, copies)},
		{"pass_env", []string{"GOCACHE", "GIT_CONFIG_GLOBAL", "SFY_HOME"}, slices.Concat(allowed, []string{"GOCACHE=/cache", "GIT_CONFIG_GLOBAL=/gitconfig"}, copies)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := serveEnv(environ, "/home", "claude", tt.passEnv)

			if !slices.Equal(got, tt.want) {
				t.Errorf("serveEnv() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestServeEnvironPassesTheVariablesOfTheConfiguredProvider(t *testing.T) {
	cases := []struct {
		name      string
		loginPath func(context.Context) ([]string, error)
	}{
		{"no login shell", nil},
		{"the login shell answers", func(context.Context) ([]string, error) { return nil, nil }},
		{"the login shell fails", func(context.Context) ([]string, error) { return nil, errors.New("no shell") }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := options{home: t.TempDir(), config: config.Config{Provider: "claude"}, environ: []string{"ANTHROPIC_API_KEY=k"}, loginPath: c.loginPath}

			got := o.serveEnviron()

			if !slices.Contains(got, "ANTHROPIC_API_KEY=k") {
				t.Errorf("serveEnviron() = %v, want ANTHROPIC_API_KEY=k in it", got)
			}
		})
	}
}

func TestServeEnvNeverPassesAnEmptyPath(t *testing.T) {
	for _, e := range serveEnv([]string{"PATH="}, "/home", "claude", nil) {
		if strings.HasPrefix(e, "PATH") {
			t.Errorf("passed %q", e)
		}
	}
}

// serveRun holds what startedServe observed: the parsed command, its raw arguments, and the factory folder.
type serveRun struct {
	parsed  envruntest.Command
	command []string
	home    string
}

// startedServe runs up with a token in the environment and returns the parsed serve command.
func startedServe(t *testing.T) serveRun {
	t.Helper()
	r := newRig(t)
	r.o.environ = []string{"PATH=/usr/bin", "GITHUB_TOKEN=s3cret-token"}
	if err := run(r.o); err != nil {
		t.Fatal(err)
	}
	command := r.m.starts[0][2:]
	return serveRun{parsed: envruntest.Parse(t, command), command: command, home: r.o.home}
}

func TestServeCommandHoldsNoEnvironmentValue(t *testing.T) {
	s := startedServe(t)

	if strings.Contains(strings.Join(s.command, " "), "s3cret-token") {
		t.Errorf("command holds the token: %v", s.command)
	}
}

func TestServeEnvFileHasMode0600(t *testing.T) {
	s := startedServe(t)

	info, err := os.Stat(s.parsed.File)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("env file %v, %v", info, err)
	}
}

func TestServeEnvFileHoldsTheServeEnvironment(t *testing.T) {
	s := startedServe(t)

	if want := []string{"SFY_HOME=" + s.home, "PATH=/usr/bin", "GITHUB_TOKEN=s3cret-token"}; !reflect.DeepEqual(s.parsed.Env, want) {
		t.Errorf("env file holds %q", s.parsed.Env)
	}
}

// loginPathGives returns a login PATH lookup that gives entries and err.
func loginPathGives(entries []string, err error) func(context.Context) ([]string, error) {
	return func(context.Context) ([]string, error) { return entries, err }
}

func TestServeEnvAppendsTheLoginShellPathToTheCallerPath(t *testing.T) {
	cases := []struct {
		name    string
		environ []string
		login   []string
		want    []string
	}{
		{"caller PATH first", []string{"PATH=/usr/bin"}, []string{"/usr/local/go/bin", "/usr/bin", "/opt/brew/bin"}, []string{"PATH=/usr/bin:/usr/local/go/bin:/opt/brew/bin"}},
		{"no caller PATH", nil, []string{"/opt/a"}, []string{"PATH=/opt/a"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t)
			r.o.environ = c.environ
			r.o.loginPath = loginPathGives(c.login, nil)

			if err := run(r.o); err != nil {
				t.Fatal(err)
			}

			env := envruntest.Parse(t, r.m.starts[0][2:]).Env
			if want := append([]string{"SFY_HOME=" + r.o.home}, c.want...); !reflect.DeepEqual(env, want) {
				t.Errorf("env file holds %q, want %q", env, want)
			}
		})
	}
}

func TestFailedLoginPathKeepsTheCallerPathAndWarnsInTheLog(t *testing.T) {
	r := newRig(t)
	r.o.loginPath = loginPathGives(nil, errors.New("boom"))

	if err := run(r.o); err != nil {
		t.Fatal(err)
	}

	env := envruntest.Parse(t, r.m.starts[0][2:]).Env
	if want := []string{"SFY_HOME=" + r.o.home, "PATH=/usr/bin"}; !reflect.DeepEqual(env, want) {
		t.Errorf("env file holds %q, want %q", env, want)
	}
	log, err := os.ReadFile(filepath.Join(r.o.home, "sfy.log"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(log), "\n"), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], "warning") || !strings.Contains(lines[0], "boom") {
		t.Errorf("sfy.log holds %q, want one warning line about boom", log)
	}
}

func TestRunningServeSkipsTheLoginPath(t *testing.T) {
	r := newRig(t)
	r.m.answering = true
	r.o.loginPath = func(context.Context) ([]string, error) {
		t.Error("the login shell ran while the sfy process answers")
		return nil, nil
	}

	if err := run(r.o); err != nil {
		t.Fatal(err)
	}
}

func TestFailedServeStartLeavesNoEnvFile(t *testing.T) {
	r := newRig(t)
	r.o.environ = []string{"PATH=/usr/bin", "GITHUB_TOKEN=s3cret-token"}
	r.o.mux = failingMux{r.m}

	if err := run(r.o); err == nil {
		t.Fatal("run succeeded")
	}

	left, _ := os.ReadDir(filepath.Join(r.o.home, "sessions", "sfy"))
	if len(left) != 0 {
		t.Errorf("env files stay: %v", left)
	}
}

// failingMux fails every start.
type failingMux struct{ *fakeMux }

func (failingMux) Start(string, string, []string) error { return errors.New("no pane") }

func TestUpWarnsWhenHomeIsNotTrusted(t *testing.T) {
	r := newRig(t)
	r.l.warning = "some warning"
	if err := run(r.o); err != nil {
		t.Fatal(err)
	}
	if len(r.l.trustAsked) != 1 || r.l.trustAsked[0] != r.o.home {
		t.Errorf("asked %v, want the factory folder", r.l.trustAsked)
	}
	if !strings.Contains(r.err.String(), "some warning") {
		t.Errorf("stderr: %q", r.err.String())
	}
	if len(r.l.specs) != 1 || r.out.Len() == 0 {
		t.Errorf("up must still start the lead: %v, stdout %q", r.l.specs, r.out.String())
	}
}

func TestUpSaysNothingWhenHomeIsTrusted(t *testing.T) {
	r := newRig(t)
	if err := run(r.o); err != nil {
		t.Fatal(err)
	}
	if r.err.Len() != 0 {
		t.Errorf("stderr: %q", r.err.String())
	}
}

func TestUpDoesNotWarnWhenLeadAlreadyRuns(t *testing.T) {
	r := newRig(t)
	r.l.warning = "some warning"
	r.m.alive["lead"] = true
	if err := run(r.o); err != nil {
		t.Fatal(err)
	}
	if r.err.Len() != 0 || len(r.l.trustAsked) != 0 {
		t.Errorf("stderr %q, asked %v", r.err.String(), r.l.trustAsked)
	}
}
