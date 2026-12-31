// Package launcher joins a multiplexer and a provider into the engine's Launcher.
package launcher

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/agentprefix"
	"github.com/JacobJNilsson/simple-factory/internal/arrival"
	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/engine/delivery"
	"github.com/JacobJNilsson/simple-factory/internal/envrun"
	"github.com/JacobJNilsson/simple-factory/internal/mux"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/provider"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

// Launcher is the engine's Launcher and delivery channel, with the calls that starting sfy needs for the lead.
type Launcher interface {
	engine.Launcher
	delivery.Channel
	// Preflight checks that a session of the kind can start through the adapter of the harness.
	Preflight(harness, kind string) error
	// Ready reports whether the latest start of the session of name proved that it runs.
	Ready(name string) bool
	// Rules returns the lead's provider's text for each slot of the built-in prompt of kind, keyed by slot name.
	Rules(kind string) map[string]string
	// ShowLead shows the lead's session again with the show_lead template.
	ShowLead(name string) error
	// StartLead starts the lead. It resumes the last conversation when it can, and reports whether it did.
	StartLead(spec session.Spec) (resumed bool, err error)
	// LeadCommand prepares the lead's session and returns the argv that runs it, without starting a session.
	// The caller runs the argv in its own terminal. resumed reports whether the argv resumes the last conversation.
	LeadCommand(spec session.Spec) (argv []string, resumed bool, err error)
	// TrustWarning returns a warning when the provider would stop the lead at a trust prompt for dir.
	TrustWarning(dir string) string
}

// TempDirs hands out the temporary folder of a session.
type TempDirs interface {
	// For returns the folder of the session of name, and creates it when it is missing.
	For(name string) (string, error)
}

// ReportSockets opens the socket that a session reports on.
type ReportSockets interface {
	// Listen opens the socket of the session of spec in its temporary folder dir, and returns the socket's path.
	Listen(spec session.Spec, dir string) (string, error)
}

// Options holds the settings of a Launcher.
type Options struct {
	// Adapters holds the provider of each session harness, keyed by harness name.
	Adapters map[string]provider.Provider
	// Fallback names the adapter of a spec with no harness, such as the lead. It must be a key of Adapters.
	Fallback string
	// Home is the factory folder. Each session gets a folder below its sessions folder.
	Home string
	// Layers are the folders that the role prompts come from, lowest first, as config.Layers returns them.
	// Without layers, each session gets the built-in prompts.
	Layers []string
	// QuickList is true when the lead's prompt offers the list quick.
	QuickList bool
	// Bin is the path of the sfy binary. Each session starts through its run command and finds it first on PATH.
	Bin string
	// PassEnv names the variables of sfy's environment that workers and reviewers keep, unless their agent has its own list.
	PassEnv []string
	// LeadWait is how long a started lead may take to prove its start, before the start counts as failed.
	LeadWait time.Duration
	// Prefix goes in front of each worker's and reviewer's command, and never in front of the lead's. Its zero value adds nothing.
	Prefix agentprefix.Prefix
	// TempDirs gives each worker and reviewer a temporary folder of its own. When it is nil, they get none.
	TempDirs TempDirs
	// Reports opens the report socket of each session whose provider asks for one. When it is nil, such a session cannot start.
	Reports ReportSockets
	// Log gets one line for each failure that does not stop a call, such as a failed show. It may be nil.
	Log io.Writer
	// Warn gets the reason at each session start that refuses the env file of the factory. It may be nil.
	// A start can run while the engine holds its lock, so Warn must not take that lock.
	Warn func(text string)
}

type launcher struct {
	mux.Mux
	Options
	// trustTold records that the lead heard about a failed trust mark, so it hears only once in each sfy process.
	trustTold *atomic.Bool
}

// workerResumeGrace is how long a resumed worker or reviewer must run before sfy counts the resume as working.
// It is long enough for a failed resume to exit. Tests shorten it.
var workerResumeGrace = 2 * time.Second

// leadPoll is the pause between two checks of a starting lead. Tests shorten it.
var leadPoll = 500 * time.Millisecond

// WithAdapters returns a Launcher that starts each session in m through the adapter of its harness.
// A harness with no adapter fails to start.
// CONTRACT: callers take an interface, so WithAdapters returns it.
func WithAdapters(m mux.Mux, o Options) Launcher {
	return launcher{Mux: m, Options: o, trustTold: new(atomic.Bool)}
}

// LeadStartError reports a lead start that gave no proof that the lead runs. Why says what went wrong.
type LeadStartError struct {
	Why string
	// Pane holds the last lines that the lead's terminal showed. It may hold chat text, so Error leaves it out.
	Pane string
	// PaneNote says why Pane is empty, and is empty when Pane has text.
	PaneNote string
}

func (e *LeadStartError) Error() string { return "the lead did not start: " + e.Why }

// UnknownHarnessError reports a session harness that the launcher has no adapter for.
type UnknownHarnessError struct{ Harness string }

func (e *UnknownHarnessError) Error() string {
	return fmt.Sprintf("no adapter for the session harness %q", e.Harness)
}

// adapter returns the provider of a harness. An empty harness gets the fallback.
func (l launcher) adapter(harness string) (provider.Provider, error) {
	if harness == "" {
		harness = l.Fallback
	}
	p, ok := l.Adapters[harness]
	if !ok {
		return nil, &UnknownHarnessError{Harness: harness}
	}
	return p, nil
}

// harnessFile is the file that names the adapter of the session of name.
func (l launcher) harnessFile(name string) string {
	return filepath.Join(l.Home, "sessions", name, "harness")
}

// adapterOf returns the provider that runs the session of name.
// A session with no readable harness file, or with a name that has no adapter, gets the fallback.
func (l launcher) adapterOf(name string) provider.Provider {
	harness, err := os.ReadFile(l.harnessFile(name))
	if err == nil {
		if p, ok := l.Adapters[string(harness)]; ok {
			return p
		}
	}
	return l.Adapters[l.Fallback]
}

// Preflight checks that a session of the kind can start through the harness's adapter.
func (l launcher) Preflight(harness, kind string) error {
	p, err := l.adapter(harness)
	if err != nil {
		return err
	}
	return p.Preflight(kind)
}

// Start prepares the session's command, runs it in a new session, and shows the session.
// The lead runs the show_lead template and every other agent runs the show template.
// A failed show leaves the start successful, because the agent runs either way.
// A worker or a reviewer spec with Resume goes to resume, which never starts a new conversation.
func (l launcher) Start(spec session.Spec) error {
	if spec.Kind == "lead" {
		_, err := l.StartLead(spec)
		return err
	}
	if spec.Resume {
		return l.resume(spec)
	}
	return l.begin(spec)
}

// Resumes reports whether the provider of the spec has a recorded conversation to continue.
func (l launcher) Resumes(spec session.Spec) bool {
	p, err := l.adapter(spec.Harness)
	return err == nil && p.Resumes(spec)
}

// ResumeError reports a resume of a worker or a reviewer that did not work. Why says what went wrong.
type ResumeError struct{ Name, Why string }

func (e *ResumeError) Error() string {
	return fmt.Sprintf("cannot resume the conversation of %s: %s", e.Name, e.Why)
}

// resume continues the recorded conversation of a worker or a reviewer.
// It fails when the provider has no recorded conversation, or when the resumed session ends within the grace time.
func (l launcher) resume(spec session.Spec) error {
	p, err := l.adapter(spec.Harness)
	if err != nil {
		return err
	}
	if !p.Resumes(spec) {
		return &ResumeError{Name: spec.Name, Why: "it has no recorded conversation"}
	}
	if err := l.begin(spec); err != nil {
		return err
	}
	time.Sleep(workerResumeGrace)
	alive, err := l.Alive(spec.Name)
	if err != nil {
		return err
	}
	if !alive {
		why := fmt.Sprintf("the session ended within %s", workerResumeGrace)
		if e := l.StartError(spec.Name); e != "" {
			why += ": " + e
		}
		return &ResumeError{Name: spec.Name, Why: why}
	}
	return nil
}

// StartError returns why the program of the latest start of the session did not run, or "" when sfy knows of no failure.
func (l launcher) StartError(name string) string {
	return envrun.StartError(filepath.Join(l.Home, "sessions", name))
}

// StartLead starts the lead and resumes its last conversation when the provider can.
// It returns only after the provider proves the start, or with an error, such as a *LeadStartError.
// When a resume gives no proof, it logs why and starts a new conversation once.
func (l launcher) StartLead(spec session.Spec) (bool, error) {
	p, err := l.adapter(spec.Harness)
	if err != nil {
		return false, err
	}
	resumed := !spec.Fresh && p.Resumes(spec)
	retry, err := l.tryLead(p, spec)
	if err == nil || !resumed || !retry {
		return resumed && err == nil, err
	}
	l.logf("the resume of %s failed, so sfy starts a new conversation: %v", spec.Name, err)
	spec.Fresh = true
	_, err = l.tryLead(p, spec)
	return false, err
}

// tryLead stops what remains of the lead, starts it once and waits for the proof of the start.
// It reports retry when the start gave no proof and its session is gone, so another start cannot meet the old one.
func (l launcher) tryLead(p provider.Provider, spec session.Spec) (retry bool, err error) {
	if err := l.stopRemains(spec.Name); err != nil {
		return false, err
	}
	if err := l.begin(spec); err != nil {
		return false, err
	}
	pane := &leadPane{m: l.Mux, name: spec.Name}
	failed := l.confirmLead(p, spec.Name, pane)
	if failed == nil {
		return false, nil
	}
	pane.read()
	pane.fill(failed)
	if err := l.stopRemains(spec.Name); err != nil {
		return false, errors.Join(failed, err)
	}
	return true, failed
}

// stopRemains stops the session of name. It ignores a failed stop only when the session is then gone.
func (l launcher) stopRemains(name string) error {
	err := l.Stop(name)
	if err == nil {
		return nil
	}
	alive, aerr := l.Alive(name)
	if aerr != nil {
		return errors.Join(err, aerr)
	}
	if alive {
		return err
	}
	return nil
}

// confirmLead reads the lead's terminal into pane and checks the lead every leadPoll, until the provider proves the start while the session lives.
// It fails at LeadWait, or after two gone answers in a row, because one gone answer can be wrong while a terminal starts.
func (l launcher) confirmLead(p provider.Provider, name string, pane *leadPane) *LeadStartError {
	deadline := time.Now().Add(l.LeadWait)
	goneInARow := 0
	for {
		pane.read()
		ready := p.Ready(name)
		alive, err := l.Alive(name)
		switch {
		case err != nil:
			goneInARow = 0
		case alive && ready:
			return nil
		case alive:
			goneInARow = 0
		default:
			goneInARow++
		}
		if goneInARow == 2 {
			return &LeadStartError{Why: "its session ended before its SessionStart hook ran"}
		}
		if !time.Now().Before(deadline) {
			why := fmt.Sprintf("its SessionStart hook did not run within %s", l.LeadWait)
			if err != nil {
				why += ": " + err.Error()
			}
			return &LeadStartError{Why: why}
		}
		time.Sleep(leadPoll)
	}
}

// LeadCommand returns the argv that runs the lead and whether it resumes the last conversation.
// It starts no session and runs no show template.
func (l launcher) LeadCommand(spec session.Spec) ([]string, bool, error) {
	// The provider records a new conversation in Command, so it must answer Resumes first.
	p, err := l.adapter(spec.Harness)
	if err != nil {
		return nil, false, err
	}
	if err := p.Preflight(spec.Kind); err != nil {
		return nil, false, err
	}
	resumed := !spec.Fresh && p.Resumes(spec)
	argv, err := l.prepare(p, spec)
	return argv, resumed, err
}

// begin runs the session's command in a new session and shows the session.
// A worker or a reviewer runs behind the prefix, and starts nothing when the prefix's probe fails.
func (l launcher) begin(spec session.Spec) error {
	p, err := l.adapter(spec.Harness)
	if err != nil {
		return err
	}
	if err := p.Preflight(spec.Kind); err != nil {
		return err
	}
	argv, err := l.command(p, spec)
	if err != nil {
		return err
	}
	// The write comes before the start, so the first call for the running session finds its adapter.
	harness := cmp.Or(spec.Harness, l.Fallback)
	if err := os.WriteFile(l.harnessFile(spec.Name), []byte(harness), 0o600); err != nil {
		return err
	}
	if err := l.Mux.Start(spec.Name, spec.Dir, argv); err != nil {
		return err
	}
	show := l.Show
	if spec.Kind == "lead" {
		show = l.ShowLead
	}
	if err := show(spec.Name); err != nil && l.Log != nil {
		_, _ = fmt.Fprintf(l.Log, "%s show of %s failed: %v\n", time.Now().Format(time.RFC3339), spec.Name, err)
	}
	return nil
}

// command returns the session's argv. A worker or a reviewer gets it behind the probed prefix, after a trust of its folder.
func (l launcher) command(p provider.Provider, spec session.Spec) ([]string, error) {
	if spec.Kind != "worker" && spec.Kind != "reviewer" {
		return l.prepare(p, spec)
	}
	if err := l.Prefix.Probe(context.Background()); err != nil {
		return nil, err
	}
	l.trust(p, spec)
	argv, err := l.prepare(p, spec)
	if err != nil {
		return nil, err
	}
	return l.Prefix.Wrap(argv), nil
}

// trust asks the provider to trust the session's TrustDir, so the agent shows no trust dialog.
// A failure never stops the start. sfy logs each failure and tells the lead about the first one of this process.
func (l launcher) trust(p provider.Provider, spec session.Spec) {
	err := p.Trust(spec.TrustDir)
	if err == nil {
		return
	}
	l.logf("trust of %s for %s failed: %v", spec.TrustDir, spec.Name, err)
	if l.trustTold.Swap(true) {
		return
	}
	text := fmt.Sprintf("sfy could not mark %s trusted: %v. The agent may show the trust dialog.", spec.TrustDir, err)
	if err := l.Notify(protocol.Lead, text); err != nil {
		l.logf("note to the lead about the trust of %s failed: %v", spec.TrustDir, err)
	}
}

func (l launcher) logf(format string, args ...any) {
	if l.Log != nil {
		_, _ = fmt.Fprintf(l.Log, "%s %s\n", time.Now().Format(time.RFC3339), fmt.Sprintf(format, args...))
	}
}

// Rules asks the lead's provider for its text of each slot of the built-in prompt of kind.
func (l launcher) Rules(kind string) map[string]string { return l.Adapters[l.Fallback].Rules(kind) }

// TrustWarning asks the provider whether it would stop at a trust prompt for dir.
func (l launcher) TrustWarning(dir string) string { return l.Adapters[l.Fallback].TrustWarning(dir) }

// RefusedCommand asks the lead's provider whether the slash command name ends or replaces its conversation.
func (l launcher) RefusedCommand(name string) bool {
	return l.Adapters[l.Fallback].RefusedCommand(name)
}

// The calls below take only a session name, so each one asks the adapter that the session's harness file names.

// Ready asks the provider for the proof of the session's latest start.
func (l launcher) Ready(name string) bool { return l.adapterOf(name).Ready(name) }

// Deliver gives text to the session through the provider.
func (l launcher) Deliver(name, text, messageID string) (bool, error) {
	return l.adapterOf(name).Deliver(name, text, messageID)
}

// DeliverNote gives a plain note to the session through the provider.
func (l launcher) DeliverNote(name, text, id string) (bool, error) {
	return l.adapterOf(name).DeliverNote(name, text, id)
}

// Stuck asks the provider whether delivered text waits for a session that cannot take it.
func (l launcher) Stuck(name string) bool { return l.adapterOf(name).Stuck(name) }

// Pending asks the provider whether delivered text still waits for the session.
func (l launcher) Pending(name string) bool { return l.adapterOf(name).Pending(name) }

// CanTell asks the provider whether it can tell if texts reach the session.
func (l launcher) CanTell(name string) (bool, string) { return l.adapterOf(name).CanTell(name) }

// Signs asks the provider whether the texts with the ids reached the session.
func (l launcher) Signs(name string, ids []string) []arrival.Sign {
	return l.adapterOf(name).Signs(name, ids)
}

// Drain takes the stuck text of the session from the provider.
func (l launcher) Drain(name string) (string, error) { return l.adapterOf(name).Drain(name) }

// unknownError reports a multiplexer name with no config set and no built-in set.
type unknownError struct{ Name string }

func (e *unknownError) Error() string { return fmt.Sprintf("unknown multiplexer %q", e.Name) }

// Mux builds the multiplexer that cfg.Multiplexer names, for the factory folder home. A config set wins over a built-in set.
func Mux(cfg config.Config, home string, names mux.Names) (mux.Mux, error) {
	name := cfg.Multiplexer
	if m, ok := cfg.Multiplexers[name]; ok {
		t, err := mux.FromMap(m)
		if err != nil {
			return nil, fmt.Errorf("multiplexer %q: %w", name, err)
		}
		return mux.RunnerFor(t, home, names), nil
	}
	t, ok := mux.Builtin(name)
	if !ok {
		return nil, &unknownError{Name: name}
	}
	return mux.RunnerFor(t, home, names), nil
}
