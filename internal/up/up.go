// Package up starts the sfy process and the lead, and runs the sfy process.
package up

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/agentproc"
	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/envrun"
	"github.com/JacobJNilsson/simple-factory/internal/launcher"
	"github.com/JacobJNilsson/simple-factory/internal/loginpath"
	"github.com/JacobJNilsson/simple-factory/internal/mux"
	"github.com/JacobJNilsson/simple-factory/internal/prompts"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/provider/harness"
	"github.com/JacobJNilsson/simple-factory/internal/registration"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

// ErrNotAnswering reports that the sfy process did not answer in time after it started.
var ErrNotAnswering = errors.New("the sfy process did not answer on its socket in time")

// ErrServeExited reports that the sfy process's session ended while up waited for it.
var ErrServeExited = errors.New("the sfy process exited, see sfy.log in the factory folder")

// leadFailedError reports a lead that failed to start after the sfy process started.
type leadFailedError struct{ err error }

func (e *leadFailedError) Error() string {
	return "sfy process started, lead failed: " + e.err.Error()
}

func (e *leadFailedError) Unwrap() error { return e.err }

// serveSession is the multiplexer session that runs the sfy process.
const serveSession = "sfy"

// startRules points the lead at the lead-memory part, so a layer that replaces the part also decides what the lead reads at a start.
const startRules = "Follow the start rules of your prompt's memory section."

// leadPrompt names the folder, so the lead needs no command to find it.
func leadPrompt(home string) string {
	return "Your factory folder is " + home + ". " + startRules + " Then wait for the operator."
}

// resumePrompt is the first message of a resumed lead. Its conversation already holds the full prompt.
func resumePrompt(home string) string {
	return "sfy started again. Your factory folder is " + home + ". " + startRules
}

// leadWakePrompt is the first message of a lead that sfy woke for a message.
func leadWakePrompt(home string) string {
	return "sfy woke you, because a message arrived. Your factory folder is " + home + ". " + startRules + " Then run sfy inbox."
}

// leadSpec returns the spec of the lead, with resume as the first message of a resumed conversation.
func (o options) leadSpec(resume string) session.Spec {
	return session.Spec{
		Name: leadSession, Kind: protocol.Lead, Dir: o.leadDir(), Model: o.config.Models.Lead, Prompt: leadPrompt(o.home),
		ResumePrompt: resume,
	}
}

// wakeSpec returns the func that gives the engine the spec of a lead wake. It records the prompt first, as every lead start does.
func (o options) wakeSpec() func() (session.Spec, error) {
	return func() (session.Spec, error) {
		if _, err := recordLeadPrompt(o.home, o.layers); err != nil {
			return session.Spec{}, err
		}
		return o.leadSpec(leadWakePrompt(o.home)), nil
	}
}

// leadPromptPath is the file that holds the prompt of the running lead.
func leadPromptPath(home string) string { return filepath.Join(home, "lead-prompt.md") }

// recordLeadPrompt saves the lead's prompt that a build uses now, and reports whether it differs from the saved one.
// A missing file counts as a change, because the lead may predate the file.
func recordLeadPrompt(home string, layers []string) (changed bool, err error) {
	text, err := prompts.Role(protocol.Lead, layers, false)
	if err != nil {
		return false, err
	}
	path := leadPromptPath(home)
	old, err := os.ReadFile(path)
	if err == nil && string(old) == text {
		return false, nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	return true, os.WriteFile(path, []byte(text), 0o600)
}

// options holds what run needs, so tests can replace each part.
type options struct {
	home string
	// layers are the folders that the lead's prompt comes from, lowest first.
	layers []string
	// dir is the working folder, where the lead works. It is empty for the default factory, whose lead works in home.
	dir    string
	config config.Config
	// bin is the absolute path of the sfy binary.
	bin string
	// environ is the environment of the host, as KEY=VALUE entries. The sfy process gets part of it.
	environ []string
	// loginPath returns the PATH entries of the user's login shell, which the sfy process gets after the PATH of environ.
	// A nil loginPath adds nothing.
	loginPath func(context.Context) ([]string, error)
	// mux runs the sfy process, and launcher starts the lead.
	mux      mux.Mux
	launcher launcher.Launcher
	// answers reports whether a sfy process answers on its socket.
	answers func() bool
	// call sends a request to the running sfy process.
	call func(protocol.Request) (protocol.Answer, error)
	// wait limits how long run waits for the socket, and poll sets the pause between checks.
	wait, poll time.Duration
	out        io.Writer
	// warn receives warnings. They never stop up.
	warn io.Writer
	// brew runs brew with the given arguments and returns what brew printed.
	brew func(environ []string, args ...string) ([]byte, error)
	// whoami returns the address of the terminal that sfy runs in. An empty address means that the set has no whoami template.
	whoami func() (string, error)
	// exec runs argv in the folder dir in place of the sfy process, as a started session runs in its folder.
	// It returns only when it fails.
	exec func(dir string, argv []string) error
	// terminal reports whether sfy runs in a terminal. A nil terminal counts as none, so the lead never runs in place.
	terminal func() bool
	// session returns the id of the agent session that runs the command, or an empty string.
	session func() string
	// spawn starts a detached process and returns at once. Only headless mode uses it.
	spawn func(dir string, env, argv []string, logPath string) (detached, error)
	// move moves the factory folder from the old name of the lead to the new one. A nil move moves nothing.
	move func() error
	// headless starts the sfy process detached and starts no lead, whatever the config says. The --headless flag sets it.
	headless bool
}

// moveToLead runs o.move. It runs before each check of whether the lead runs, because a lead that an older sfy started runs under the old name.
func (o options) moveToLead() error {
	if o.move == nil {
		return nil
	}
	return o.move()
}

// leadDir returns the working directory of the lead.
func (o options) leadDir() string {
	if o.dir != "" {
		return o.dir
	}
	return o.home
}

// leadAddressPath is the file that records the address of a lead that runs in the operator's terminal.
func leadAddressPath(home string) string { return registration.AddressPath(home) }

// leadGone reports whether the process of a lead that runs in the operator's terminal has ended.
func leadGone(home string) func() (bool, error) {
	return func() (bool, error) { return agentproc.Gone(registration.PidPath(home)) }
}

// run starts what is missing: notes.md, the sfy process and the lead.
// A lead that is missing runs in this terminal when sfy has a terminal and the set can name it.
// When the lead already runs, run shows it again. When run also started the sfy process, the lead gets the note that sfy restarted.
func run(o options) error {
	started, leadAlive, err := o.ensure(true)
	if err != nil {
		return err
	}
	if !leadAlive {
		return report(o.out, started)
	}
	// With the lead alive, ensure can only have started the sfy process, as after sfy down.
	serveStarted := len(started) > 0
	if serveStarted {
		if err := reportList(o.out, "Started", started); err != nil {
			return err
		}
	}
	if err := o.showRunningLead(); err != nil {
		return err
	}
	if !serveStarted {
		return nil
	}
	return o.noteLead(nil)
}

// showRunningLead shows the lead that runs, so the operator gets it where they started sfy.
func (o options) showRunningLead() error {
	// The operator already works in the terminal of a registered agent, and showing it would move that terminal.
	if (registration.Folder{Home: o.home}).Registered() {
		_, err := fmt.Fprintln(o.out, "The registered lead already runs.")
		return err
	}
	if err := o.launcher.ShowLead(leadSession); err != nil {
		return err
	}
	_, err := fmt.Fprintln(o.out, "The lead already runs and was shown.")
	return err
}

// runHeadless starts only the sfy process, detached, unless it answers already.
// It never asks whether the lead runs, because that check can clear a registration whose terminal is gone.
func runHeadless(o options) error {
	if err := o.prepare(); err != nil {
		return err
	}
	if o.answers() {
		_, err := fmt.Fprintln(o.out, "The sfy process already runs.")
		return err
	}
	if err := o.startServe(); err != nil {
		return err
	}
	_, err := fmt.Fprintf(o.out, "Started the sfy process (headless, log in %s).\n", filepath.Join(o.home, logName))
	return err
}

// prepare creates the factory folder and notes.md, and moves the folder of a lead with an old name.
func (o options) prepare() error {
	if err := os.MkdirAll(o.home, 0o700); err != nil {
		return err
	}
	if err := ensureNotes(o.home, o.layers); err != nil {
		return err
	}
	return o.moveToLead()
}

// ensure starts what is missing and returns what it started. It reports whether the lead ran before.
// With inPlace set, a missing lead replaces this process when the set names this terminal.
// Only the operator's own command may do that, so restart passes false.
func (o options) ensure(inPlace bool) (started []string, leadAlive bool, err error) {
	if err := o.prepare(); err != nil {
		return nil, false, err
	}
	serveStarted := false
	if !o.answers() {
		if err := o.startServe(); err != nil {
			return nil, false, err
		}
		serveStarted = true
		started = append(started, "the sfy process")
	}
	alive, err := o.launcher.Alive(leadSession)
	if err != nil {
		return nil, false, err
	}
	if !alive {
		if w := o.launcher.TrustWarning(o.leadDir()); w != "" {
			_, _ = fmt.Fprintln(o.warn, "sfy: warning: "+w)
		}
		if _, err := recordLeadPrompt(o.home, o.layers); err != nil {
			return nil, false, err
		}
		spec := o.leadSpec(resumePrompt(o.home))
		if inPlace {
			placed, err := o.startInPlace(spec, started)
			if err != nil {
				return nil, false, err
			}
			if placed {
				return append(started, "the lead (in this terminal)"), false, nil
			}
		}
		resumed, err := o.launcher.StartLead(spec)
		if err != nil {
			o.printLeadPane(err)
			if serveStarted {
				return nil, false, &leadFailedError{err: err}
			}
			return nil, false, err
		}
		if resumed {
			started = append(started, "the lead (resumed conversation)")
		} else {
			started = append(started, "the lead (new conversation)")
		}
	}
	return started, alive, nil
}

// printLeadPane prints the terminal text of a failed lead start to warn, and nothing for another error.
// A caller that keeps only the end of stderr still gets the error, because the error comes after this text.
func (o options) printLeadPane(err error) {
	var failed *launcher.LeadStartError
	if !errors.As(err, &failed) {
		return
	}
	if failed.Pane == "" {
		_, _ = fmt.Fprintf(o.warn, "No terminal output: %s.\n", failed.PaneNote)
		return
	}
	text := "Last lines of the lead's terminal:\n"
	for _, line := range strings.Split(failed.Pane, "\n") {
		text += "  | " + line + "\n"
	}
	_, _ = io.WriteString(o.warn, text)
}

// startInPlace turns this terminal into the lead. It reports false when it did not, so the caller starts the lead through the set.
// It does not when sfy has no terminal, when the set has no whoami template, when whoami fails or prints nothing, or when the replacement fails.
// Without a terminal it never runs whoami, because whoami could then name another terminal.
// A failed whoami goes to warn. The address and the process record are written before the replacement, and removed when it fails.
// After it records the address, startInPlace runs show_lead. A failure of show_lead goes to warn and does not stop the start.
// A real replacement never returns. A test replacement returns nil, and startInPlace then reports true.
func (o options) startInPlace(spec session.Spec, started []string) (bool, error) {
	if o.whoami == nil || o.exec == nil || o.terminal == nil || !o.terminal() {
		return false, nil
	}
	address, err := o.whoami()
	if err != nil {
		_, _ = fmt.Fprintln(o.warn, "sfy: warning: whoami failed, so the lead starts through the set: "+err.Error())
		return false, nil
	}
	if address == "" {
		return false, nil
	}
	argv, _, err := o.launcher.LeadCommand(spec)
	if err != nil {
		return false, err
	}
	path := leadAddressPath(o.home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, err
	}
	if err := os.WriteFile(path, []byte(address+"\n"), 0o600); err != nil {
		return false, err
	}
	// The exec keeps the pid and the start time, so the record names the lead process that replaces sfy.
	self, err := agentproc.Self()
	if err == nil {
		err = agentproc.Write(registration.PidPath(o.home), self)
	}
	if err != nil {
		return false, errors.Join(err, forgetInPlace(o.home))
	}
	if len(started) > 0 {
		if err := reportList(o.out, "Started", started); err != nil {
			return false, err
		}
	}
	// The recorded address is now the lead's {name}, so show_lead can arrange the terminal around it.
	if err := o.launcher.ShowLead(leadSession); err != nil {
		_, _ = fmt.Fprintln(o.warn, "sfy: warning: show_lead failed, the lead still starts in this terminal: "+err.Error())
	}
	_, _ = fmt.Fprintln(o.out, "Starting the lead in this terminal.")
	if err := o.exec(spec.Dir, argv); err != nil {
		_, _ = fmt.Fprintln(o.warn, "sfy: warning: could not start the lead in this terminal, so it starts through the set: "+err.Error())
		return false, forgetInPlace(o.home)
	}
	return true, nil
}

// forgetInPlace removes the address and the process record that startInPlace writes.
func forgetInPlace(home string) error {
	var errs []error
	for _, path := range []string{leadAddressPath(home), registration.PidPath(home)} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func report(out io.Writer, started []string) error {
	if len(started) == 0 {
		_, err := fmt.Fprintln(out, "Everything already runs.")
		return err
	}
	return reportList(out, "Started", started)
}

// ensureNotes creates an empty notes.md in home that only the operator's user can read.
// It creates nothing when a layer replaces the lead-memory part, because only the default part names notes.md.
func ensureNotes(home string, layers []string) error {
	base, _, err := prompts.Sources(prompts.LeadMemoryPart, layers)
	if err != nil || base != prompts.DefaultBase {
		return err
	}
	f, err := os.OpenFile(filepath.Join(home, "notes.md"), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return f.Close()
}

// startServe starts the sfy process, unless it runs, and waits for the socket.
// It runs in a multiplexer session, or detached when the config or the --headless flag sets headless.
func (o options) startServe() error {
	if o.config.Headless || o.headless {
		return o.startHeadless()
	}
	alive, err := o.mux.Alive(serveSession)
	if err != nil {
		return err
	}
	if !alive {
		dir := filepath.Join(o.home, "sessions", serveSession)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		// The sfy process is no session, so it gets no process record.
		command, err := envrun.Wrap(dir, o.serveEnviron(), true, false, o.bin, []string{o.bin, "serve"})
		if err != nil {
			return err
		}
		if err := o.mux.Start(serveSession, o.home, command); err != nil {
			// The env file holds secrets, and nothing will run it now.
			return errors.Join(err, envrun.Clean(dir))
		}
	}
	return o.waitAnswering(func() (bool, error) { return o.mux.Alive(serveSession) })
}

// loginPathTimeout bounds the run of the login shell, because a startup file that never ends would stop the start of the sfy process.
const loginPathTimeout = 5 * time.Second

// serveEnviron returns the environment of the sfy process: serveEnv of environ with the login shell's PATH entries after the caller's PATH.
// When the login shell fails, the caller's PATH stays and sfy.log gets one warning line.
func (o options) serveEnviron() []string {
	if o.loginPath == nil {
		return serveEnv(o.environ, o.home, o.config.Provider)
	}
	ctx, cancel := context.WithTimeout(context.Background(), loginPathTimeout)
	defer cancel()
	entries, err := o.loginPath(ctx)
	if err != nil {
		line := fmt.Sprintf("%s warning: PATH stays as given, because the login shell failed: %v\n", time.Now().Format(time.RFC3339), err)
		_, _ = io.WriteString(logAppender{path: filepath.Join(o.home, logName)}, line)
		return serveEnv(o.environ, o.home, o.config.Provider)
	}
	environ := slices.DeleteFunc(slices.Clone(o.environ), func(entry string) bool { return strings.HasPrefix(entry, "PATH=") })
	path := loginpath.Merge(envValue(o.environ, "PATH"), entries)
	return serveEnv(append(environ, "PATH="+path), o.home, o.config.Provider)
}

// envValue returns the last value of key in environ, as os/exec uses the last one.
func envValue(environ []string, key string) string {
	value := ""
	for _, entry := range environ {
		if k, v, ok := strings.Cut(entry, "="); ok && k == key {
			value = v
		}
	}
	return value
}

// serveEnv picks the entries of environ that the sfy process may see, and sets SFY_HOME.
// It passes the identity, locale, ssh, token and proxy variables.
// It also passes every variable with a prefix of the agent CLI that providerName names, and every LC_ and XDG_ variable.
func serveEnv(environ []string, home, providerName string) []string {
	// newParts refused a provider with no adapter.
	client, _ := harness.Lookup(providerName)
	out := []string{"SFY_HOME=" + home}
	for _, entry := range environ {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || value == "" || !passes(key, client.EnvPrefixes) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func passes(key string, agentPrefixes []string) bool {
	switch key {
	case "HOME", "USER", "LOGNAME", "SHELL", "TMPDIR", "PATH", "LANG", "SSH_AUTH_SOCK", "GH_TOKEN", "GITHUB_TOKEN":
		return true
	}
	switch strings.ToUpper(key) {
	case "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY":
		return true
	}
	for _, prefix := range append(slices.Clone(agentPrefixes), "LC_", "XDG_") {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}
