// Package launcher joins a multiplexer and a provider into the engine's Launcher.
package launcher

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync/atomic"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/agentprefix"
	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/mux"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/provider"
)

// Launcher is the engine's Launcher with the calls that starting sfy needs for the lead.
type Launcher interface {
	engine.Launcher
	// ShowLead shows the lead's session again with the show_lead template.
	ShowLead(name string) error
	// StartLead starts the lead. It resumes the last conversation when it can, and reports whether it did.
	StartLead(spec engine.SessionSpec) (resumed bool, err error)
	// LeadCommand prepares the lead's session and returns the argv that runs it, without starting a session.
	// The caller runs the argv in its own terminal. resumed reports whether the argv resumes the last conversation.
	LeadCommand(spec engine.SessionSpec) (argv []string, resumed bool, err error)
	// TrustWarning returns a warning when the provider would stop the lead at a trust prompt for dir.
	TrustWarning(dir string) string
}

type launcher struct {
	mux.Mux
	// adapters holds the provider of each session harness. fallback names the one for a spec with no harness.
	adapters map[string]provider.Provider
	fallback string
	// leadWait is how long a started lead may take to prove its start.
	leadWait time.Duration
	// prefix goes in front of each worker's and reviewer's command. Its zero value adds nothing.
	prefix agentprefix.Prefix
	log    io.Writer
	// trustTold records that the lead heard about a failed trust mark, so it hears only once in each sfy process.
	trustTold *atomic.Bool
}

// workerResumeGrace is how long a resumed worker or reviewer must run before sfy counts the resume as working.
// It is long enough for a failed resume to exit. Tests shorten it.
var workerResumeGrace = 2 * time.Second

// leadPoll is the pause between two checks of a starting lead. Tests shorten it.
var leadPoll = 500 * time.Millisecond

// New returns a Launcher that starts the provider's command in a multiplexer session, with p as the claude harness.
// A failed show goes to log, which may be nil.
// CONTRACT: callers take an interface, so New returns it.
func New(m mux.Mux, p provider.Provider, log io.Writer) Launcher {
	return WithAdapters(m, map[string]provider.Provider{"claude": p}, "claude", config.DefaultLeadStartTimeout, agentprefix.Prefix{}, log)
}

// WithAdapters returns a Launcher that starts each session through the adapter of its harness.
// fallback names the adapter of a spec with no harness, such as the lead. A harness with no adapter fails to start.
// A started lead counts as failed when it gives no proof of its start within leadWait.
// Each worker and reviewer starts behind prefix, and the lead never does.
// CONTRACT: callers take an interface, so WithAdapters returns it.
func WithAdapters(m mux.Mux, adapters map[string]provider.Provider, fallback string, leadWait time.Duration, prefix agentprefix.Prefix, log io.Writer) Launcher {
	return launcher{Mux: m, adapters: adapters, fallback: fallback, leadWait: leadWait, prefix: prefix, log: log, trustTold: new(atomic.Bool)}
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
		harness = l.fallback
	}
	p, ok := l.adapters[harness]
	if !ok {
		return nil, &UnknownHarnessError{Harness: harness}
	}
	return p, nil
}

// Preflight checks that a session of the kind can start through the harness's adapter.
func (l launcher) Preflight(harness, kind string) error {
	p, err := l.adapter(harness)
	if err != nil {
		return err
	}
	return p.Preflight(kind)
}

// Start asks the provider for the session's command, runs it in a new session, and shows the session.
// The lead runs the show_lead template and every other agent runs the show template.
// A failed show leaves the start successful, because the agent runs either way.
// A worker or a reviewer spec with Resume goes to resume, which never starts a new conversation.
func (l launcher) Start(spec engine.SessionSpec) error {
	if spec.Kind == "lead" {
		_, err := l.StartLead(spec)
		return err
	}
	if spec.Resume {
		return l.resume(spec)
	}
	return l.begin(spec)
}

// ResumeError reports a resume of a worker or a reviewer that did not work. Why says what went wrong.
type ResumeError struct{ Name, Why string }

func (e *ResumeError) Error() string {
	return fmt.Sprintf("cannot resume the conversation of %s: %s", e.Name, e.Why)
}

// resume continues the recorded conversation of a worker or a reviewer.
// It fails when the provider has no recorded conversation, or when the resumed session ends within the grace time.
func (l launcher) resume(spec engine.SessionSpec) error {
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
		return &ResumeError{Name: spec.Name, Why: fmt.Sprintf("the session ended within %s", workerResumeGrace)}
	}
	return nil
}

// StartLead starts the lead and resumes its last conversation when the provider can.
// It returns only after the provider proves the start, or with an error, such as a *LeadStartError.
// When a resume gives no proof, it logs why and starts a new conversation once.
func (l launcher) StartLead(spec engine.SessionSpec) (bool, error) {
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
func (l launcher) tryLead(p provider.Provider, spec engine.SessionSpec) (retry bool, err error) {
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
// It fails at leadWait, or after two gone answers in a row, because one gone answer can be wrong while a terminal starts.
func (l launcher) confirmLead(p provider.Provider, name string, pane *leadPane) *LeadStartError {
	deadline := time.Now().Add(l.leadWait)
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
			why := fmt.Sprintf("its SessionStart hook did not run within %s", l.leadWait)
			if err != nil {
				why += ": " + err.Error()
			}
			return &LeadStartError{Why: why}
		}
		time.Sleep(leadPoll)
	}
}

// LeadCommand returns the provider's argv for the lead and whether it resumes the last conversation.
// It starts no session and runs no show template.
func (l launcher) LeadCommand(spec engine.SessionSpec) ([]string, bool, error) {
	// The provider records a new conversation in Command, so it must answer Resumes first.
	p, err := l.adapter(spec.Harness)
	if err != nil {
		return nil, false, err
	}
	if err := p.Preflight(spec.Kind); err != nil {
		return nil, false, err
	}
	resumed := !spec.Fresh && p.Resumes(spec)
	argv, err := p.Command(spec)
	return argv, resumed, err
}

// begin runs the provider's command in a new session and shows the session.
// A worker or a reviewer runs behind the prefix, and starts nothing when the prefix's probe fails.
func (l launcher) begin(spec engine.SessionSpec) error {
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
	if err := l.Mux.Start(spec.Name, spec.Dir, argv); err != nil {
		return err
	}
	show := l.Show
	if spec.Kind == "lead" {
		show = l.ShowLead
	}
	if err := show(spec.Name); err != nil && l.log != nil {
		_, _ = fmt.Fprintf(l.log, "%s show of %s failed: %v\n", time.Now().Format(time.RFC3339), spec.Name, err)
	}
	return nil
}

// command returns the provider's argv. A worker or a reviewer gets it behind the probed prefix, after a trust of its folder.
func (l launcher) command(p provider.Provider, spec engine.SessionSpec) ([]string, error) {
	if spec.Kind != "worker" && spec.Kind != "reviewer" {
		return p.Command(spec)
	}
	if err := l.prefix.Probe(context.Background()); err != nil {
		return nil, err
	}
	l.trust(p, spec)
	argv, err := p.Command(spec)
	if err != nil {
		return nil, err
	}
	return l.prefix.Wrap(argv), nil
}

// trust asks the provider to trust the session's TrustDir, so the agent shows no trust dialog.
// A failure never stops the start. sfy logs each failure and tells the lead about the first one of this process.
func (l launcher) trust(p provider.Provider, spec engine.SessionSpec) {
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
	if l.log != nil {
		_, _ = fmt.Fprintf(l.log, "%s %s\n", time.Now().Format(time.RFC3339), fmt.Sprintf(format, args...))
	}
}

// TrustWarning asks the provider whether it would stop at a trust prompt for dir.
func (l launcher) TrustWarning(dir string) string { return l.adapters[l.fallback].TrustWarning(dir) }

// RefusedCommand asks the lead's provider whether the slash command name ends or replaces its conversation.
func (l launcher) RefusedCommand(name string) bool {
	return l.adapters[l.fallback].RefusedCommand(name)
}

// unknownError reports a multiplexer name with no config set and no built-in set.
type unknownError struct{ Name string }

func (e *unknownError) Error() string { return fmt.Sprintf("unknown multiplexer %q", e.Name) }

// Mux builds the multiplexer that cfg.Multiplexer names, for the factory folder home. A config set wins over a built-in set.
func Mux(cfg config.Config, home string) (mux.Mux, error) {
	name := cfg.Multiplexer
	if m, ok := cfg.Multiplexers[name]; ok {
		t, err := mux.FromMap(m)
		if err != nil {
			return nil, fmt.Errorf("multiplexer %q: %w", name, err)
		}
		return mux.RunnerFor(t, home), nil
	}
	t, ok := mux.Builtin(name)
	if !ok {
		return nil, &unknownError{Name: name}
	}
	return mux.RunnerFor(t, home), nil
}
