package launcher

import (
	"bytes"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/arrival"
	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/envrun/envruntest"
	"github.com/JacobJNilsson/simple-factory/internal/mux"
	"github.com/JacobJNilsson/simple-factory/internal/provider"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

type fakeMux struct {
	// starts lists each started session name. endAfterStart names sessions that end at once, and Stop clears them.
	starts        []string
	endAfterStart map[string]bool
	// lead scripts the session of the lead when it is set.
	lead      *leadScript
	name, dir string
	command   []string
	sent      string
	// stops lists each name that Stop got, and stopErr makes Stop fail.
	stops     []string
	stopErr   error
	notified  string
	notes     []string
	shown     []string
	shownLead []string
	showErr   error
	// captureErr makes every Capture fail.
	captureErr error
}

func (f *fakeMux) Start(name, dir string, command []string) error {
	f.name, f.dir, f.command = name, dir, command
	f.starts = append(f.starts, name)
	if f.lead != nil && name == "lead" {
		f.lead.start()
	}
	return nil
}
func (f *fakeMux) Send(name, text string) error { f.sent = name + ":" + text; return nil }
func (f *fakeMux) Alive(name string) (bool, error) {
	if f.lead != nil && name == "lead" {
		return f.lead.alive()
	}
	if f.endAfterStart != nil {
		// The first start of the name ends at once. A second start runs.
		started := 0
		for _, s := range f.starts {
			if s == name {
				started++
			}
		}
		return started > 0 && (!f.endAfterStart[name] || started > 1), nil
	}
	return name == "up", nil
}
func (f *fakeMux) Stop(name string) error {
	f.stops = append(f.stops, name)
	if f.stopErr != nil {
		return f.stopErr
	}
	if f.lead != nil && name == "lead" {
		f.lead.stopped = true
	}
	return nil
}
func (f *fakeMux) Notify(name, text string) error {
	f.notified = name + ":" + text
	f.notes = append(f.notes, f.notified)
	return nil
}
func (f *fakeMux) Show(name string) error {
	f.shown = append(f.shown, name)
	return f.showErr
}
func (f *fakeMux) ShowLead(name string) error {
	f.shownLead = append(f.shownLead, name)
	return f.showErr
}
func (f *fakeMux) Escape(string) error { return nil }

// Capture fails with captureErr when that is set. Otherwise it plays the lead's scripted panes.
func (f *fakeMux) Capture(name string) (string, error) {
	if f.captureErr != nil {
		return "", f.captureErr
	}
	if f.lead != nil && name == "lead" {
		return f.lead.pane(), nil
	}
	return "", nil
}

type fakeProvider struct {
	// prepared is what the latest Command call got.
	prepared provider.Session
	spec     session.Spec
	specs    []session.Spec
	// resumable is what Resumes reports for a spec that is not fresh.
	resumable bool
	// deliverable makes Deliver take a text, deliverErr makes it fail, and delivered lists the texts it took.
	deliverable bool
	deliverErr  error
	delivered   []string
	preflight   error
	// trusted lists the folders that Trust got, and trustErr makes Trust fail. onTrust runs at each Trust call.
	trusted  []string
	trustErr error
	onTrust  func()
	// refused lists the slash commands that RefusedCommand refuses.
	refused []string
	// lead scripts when the start hook of the lead runs.
	lead *leadScript
	// alwaysReady makes Ready answer true for every session.
	alwaysReady bool
	// keep is what Command returns as the variables that a clean session keeps. refuse makes Command fail.
	keep []string
	// drop is what Command returns as the variables that a clean session does not get.
	drop   []string
	refuse error
	// reportSocket makes Command ask for a report socket.
	reportSocket bool
	// rules is what Rules returns for each kind.
	rules map[string]string
}

func (p *fakeProvider) Rules(string) map[string]string { return p.rules }

func (p *fakeProvider) Ready(name string) bool {
	return p.alwaysReady || p.lead != nil && name == "lead" && p.lead.ready()
}

func (p *fakeProvider) Preflight(string) error     { return p.preflight }
func (p *fakeProvider) TrustWarning(string) string { return "" }

func (p *fakeProvider) RefusedCommand(name string) bool { return slices.Contains(p.refused, name) }

func (p *fakeProvider) Trust(dir string) error {
	p.trusted = append(p.trusted, dir)
	if p.onTrust != nil {
		p.onTrust()
	}
	return p.trustErr
}

// Deliver takes the text when deliverable is set, and fails with deliverErr when that is set.
func (p *fakeProvider) Stuck(string) bool            { return false }
func (p *fakeProvider) Pending(string) bool          { return false }
func (p *fakeProvider) Drain(string) (string, error) { return "", nil }

func (p *fakeProvider) CanTell(string) (bool, string) { return false, "" }

func (p *fakeProvider) Signs(_ string, ids []string) []arrival.Sign {
	return make([]arrival.Sign, len(ids))
}

func (p *fakeProvider) DeliverNote(name, text, id string) (bool, error) {
	return p.Deliver(name, text, id)
}

func (p *fakeProvider) Deliver(name, text, _ string) (bool, error) {
	if p.deliverErr != nil {
		return false, p.deliverErr
	}
	if p.deliverable {
		p.delivered = append(p.delivered, name+":"+text)
	}
	return p.deliverable, nil
}

func (p *fakeProvider) Resumes(spec session.Spec) bool {
	if spec.Kind == "lead" {
		return p.resumable && !spec.Fresh
	}
	return p.resumable && spec.Resume
}

func (p *fakeProvider) Command(s provider.Session) (provider.Command, error) {
	p.prepared = s
	p.spec = s.Spec
	p.specs = append(p.specs, s.Spec)
	cmd := provider.Command{Argv: []string{"agent", "--flag"}, Keep: p.keep, Drop: p.drop, ReportSocket: p.reportSocket}
	if s.TempDir != "" {
		cmd.Env = []string{"TMPDIR=" + s.TempDir}
	}
	return cmd, p.refuse
}

func TestAFailedPreflightStartsNoSession(t *testing.T) {
	want := &session.PreflightError{Msg: "no sandbox"}
	m, p := &fakeMux{}, &fakeProvider{preflight: want}

	err := testLauncher(t, m, p, nil).Start(session.Spec{Name: "worker-t1", Kind: "worker"})

	if !errors.Is(err, want) || len(m.starts) != 0 || len(p.specs) != 0 {
		t.Fatalf("err %v, starts %v, commands %d", err, m.starts, len(p.specs))
	}
}

func TestStartNeverResumesAWorker(t *testing.T) {
	workerResumeGrace = 0
	m, p := &fakeMux{}, &fakeProvider{resumable: true}
	if err := testLauncher(t, m, p, nil).Start(session.Spec{Name: "worker-t1", Kind: "worker"}); err != nil {
		t.Fatal(err)
	}
	if len(m.starts) != 1 {
		t.Errorf("starts %v", m.starts)
	}
}

func resumeSpec() session.Spec {
	return session.Spec{Name: "worker-t1", Kind: "worker", Resume: true}
}

func TestResumeThatEndsWithinTheGraceFails(t *testing.T) {
	workerResumeGrace = 0
	m, p := &fakeMux{endAfterStart: map[string]bool{"worker-t1": true}}, &fakeProvider{resumable: true}

	err := testLauncher(t, m, p, nil).Start(resumeSpec())

	var re *ResumeError
	if !errors.As(err, &re) || re.Name != "worker-t1" {
		t.Fatalf("err %v, want a ResumeError", err)
	}
	if len(m.starts) != 1 {
		t.Errorf("starts %v, want only the resume", m.starts)
	}
}

func TestResumeWithoutARecordedConversationRunsNoTemplate(t *testing.T) {
	m, p := &fakeMux{}, &fakeProvider{}

	err := testLauncher(t, m, p, nil).Start(resumeSpec())

	var re *ResumeError
	if !errors.As(err, &re) {
		t.Fatalf("err %v, want a ResumeError", err)
	}
	if len(m.starts) != 0 || len(m.shown) != 0 || len(p.specs) != 0 {
		t.Errorf("starts %v, shown %v, commands %d", m.starts, m.shown, len(p.specs))
	}
}

func TestResumeThatKeepsRunningShowsTheSessionOnce(t *testing.T) {
	workerResumeGrace = 0
	m, p := &fakeMux{endAfterStart: map[string]bool{}}, &fakeProvider{resumable: true}

	if err := testLauncher(t, m, p, nil).Start(resumeSpec()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m.starts, []string{"worker-t1"}) || !reflect.DeepEqual(m.shown, []string{"worker-t1"}) {
		t.Errorf("starts %v, shown %v", m.starts, m.shown)
	}
}

func TestStartPassesArgvNameAndDir(t *testing.T) {
	m, p := &fakeMux{}, &fakeProvider{}
	l := testLauncher(t, m, p, nil)
	spec := session.Spec{Name: "worker-t1", Dir: "/work/t1", Kind: "worker"}
	if err := l.Start(spec); err != nil {
		t.Fatal(err)
	}
	if p.spec.Name != "worker-t1" {
		t.Errorf("provider got spec %+v", p.spec)
	}
	cmd := envruntest.Parse(t, m.command).Cmd
	if m.name != "worker-t1" || m.dir != "/work/t1" || !reflect.DeepEqual(cmd, []string{"agent", "--flag"}) {
		t.Errorf("mux got %q %q %v", m.name, m.dir, m.command)
	}
}

func TestOtherCallsPassThrough(t *testing.T) {
	m := &fakeMux{}
	l := testLauncher(t, m, &fakeProvider{}, nil)
	_ = l.Send("a", "hi")
	_ = l.Stop("a")
	_ = l.Notify("a", "n")
	alive, _ := l.Alive("up")
	if m.sent != "a:hi" || !reflect.DeepEqual(m.stops, []string{"a"}) || m.notified != "a:n" || !alive {
		t.Errorf("pass through failed: %+v", m)
	}
}

func TestMuxPrefersConfigSet(t *testing.T) {
	cfg := config.Config{Multiplexer: "tmux", Multiplexers: map[string]map[string]string{
		"tmux": {"start": "s", "send": "s", "alive": "a", "stop": "x"},
	}}
	if _, err := Mux(cfg, "", mux.Names{}); err != nil {
		t.Fatal(err)
	}
	// An invalid config set shows that the config wins over the built-in one.
	cfg.Multiplexers["tmux"] = map[string]string{"start": "s"}
	if _, err := Mux(cfg, "", mux.Names{}); err == nil {
		t.Fatal("want an error from the incomplete config set")
	}
}

func TestMuxBuiltinAndUnknown(t *testing.T) {
	if _, err := Mux(config.Config{Multiplexer: "tmux"}, "", mux.Names{}); err != nil {
		t.Fatal(err)
	}
	_, err := Mux(config.Config{Multiplexer: "screenx"}, "", mux.Names{})
	var ue *unknownError
	if !errors.As(err, &ue) || ue.Name != "screenx" {
		t.Fatalf("error %v does not name the set", err)
	}
}

func TestWorkerAndReviewerFoldersAreTrustedBeforeTheSessionStarts(t *testing.T) {
	for _, kind := range []string{"worker", "reviewer"} {
		m, p := &fakeMux{}, &fakeProvider{}
		startsAtTrust := -1
		p.onTrust = func() { startsAtTrust = len(m.starts) }

		if err := testLauncher(t, m, p, nil).Start(session.Spec{Name: "a", Kind: kind, Dir: "/w/t1", TrustDir: "/repos/r"}); err != nil {
			t.Fatal(err)
		}

		if !reflect.DeepEqual(p.trusted, []string{"/repos/r"}) || startsAtTrust != 0 {
			t.Errorf("%s: trusted %v with %d sessions started", kind, p.trusted, startsAtTrust)
		}
	}
}

func TestTheLeadFolderIsNotTrusted(t *testing.T) {
	m, p := leadRig(t, provedRun)
	if err := testLauncher(t, m, p, nil).Start(session.Spec{Name: "lead", Kind: "lead", Dir: "/w"}); err != nil {
		t.Fatal(err)
	}
	if len(p.trusted) != 0 {
		t.Fatalf("trusted %v", p.trusted)
	}
}

func TestFailedTrustIsLoggedAndTheLeadHearsOnce(t *testing.T) {
	m, p := &fakeMux{}, &fakeProvider{trustErr: errors.New("locked")}
	var log bytes.Buffer
	l := testLauncher(t, m, p, &log)

	for _, name := range []string{"worker-t1", "worker-t2"} {
		if err := l.Start(session.Spec{Name: name, Kind: "worker", Dir: "/work/" + name, TrustDir: "/w/" + name}); err != nil {
			t.Fatalf("start failed: %v", err)
		}
	}

	if !reflect.DeepEqual(m.starts, []string{"worker-t1", "worker-t2"}) {
		t.Errorf("starts %v", m.starts)
	}
	for _, name := range []string{"worker-t1", "worker-t2"} {
		if want := "trust of /w/" + name + " for " + name + " failed: locked"; strings.Count(log.String(), want) != 1 {
			t.Errorf("log %q lacks %q once", log.String(), want)
		}
	}
	want := []string{"lead:sfy could not mark /w/worker-t1 trusted: locked. The agent may show the trust dialog."}
	if !reflect.DeepEqual(m.notes, want) {
		t.Errorf("notes %q, want %q", m.notes, want)
	}
}

func TestFailedShowIsLoggedAndStartSucceeds(t *testing.T) {
	m, p := leadRig(t, provedRun)
	m.showErr = errors.New("no pane")
	var log bytes.Buffer
	if err := testLauncher(t, m, p, &log).Start(session.Spec{Name: "lead", Kind: "lead", Dir: "/w"}); err != nil {
		t.Fatalf("start failed: %v", err)
	}
	if !strings.Contains(log.String(), "show of lead failed: no pane") {
		t.Errorf("log %q", log.String())
	}
}

func TestStartShowsTheLeadWithShowLead(t *testing.T) {
	m, p := leadRig(t, provedRun)
	l := testLauncher(t, m, p, nil)
	if err := l.Start(session.Spec{Name: "lead", Kind: "lead"}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m.shownLead, []string{"lead"}) || len(m.shown) != 0 {
		t.Errorf("shownLead %v, shown %v", m.shownLead, m.shown)
	}
}

func TestLeadCommandReturnsTheArgvAndStartsNoSession(t *testing.T) {
	m, p := &fakeMux{}, &fakeProvider{resumable: true}
	argv, resumed, err := testLauncher(t, m, p, nil).LeadCommand(session.Spec{Name: "lead", Kind: "lead"})
	if err != nil || !resumed {
		t.Fatalf("resumed %v, err %v", resumed, err)
	}
	if cmd := envruntest.Parse(t, argv).Cmd; !reflect.DeepEqual(cmd, []string{"agent", "--flag"}) {
		t.Errorf("argv %v", argv)
	}
	if len(m.starts) != 0 || len(m.shownLead) != 0 {
		t.Errorf("starts %v, shown %v, want none", m.starts, m.shownLead)
	}
}

func TestLeadCommandOfAFreshSpecDoesNotResume(t *testing.T) {
	m, p := &fakeMux{}, &fakeProvider{resumable: true}
	_, resumed, err := testLauncher(t, m, p, nil).LeadCommand(session.Spec{Name: "lead", Kind: "lead", Fresh: true})
	if err != nil || resumed {
		t.Fatalf("resumed %v, err %v", resumed, err)
	}
}

func TestStartShowsWorkersAndReviewersWithShow(t *testing.T) {
	m := &fakeMux{}
	l := testLauncher(t, m, &fakeProvider{}, nil)
	for _, kind := range []string{"worker", "reviewer"} {
		if err := l.Start(session.Spec{Name: kind + "-t1", Kind: kind}); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(m.shown, []string{"worker-t1", "reviewer-t1"}) || len(m.shownLead) != 0 {
		t.Errorf("shown %v, shownLead %v", m.shown, m.shownLead)
	}
}
