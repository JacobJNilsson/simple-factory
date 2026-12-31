package up

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/agentprefix"
	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/drop"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/identity"
	"github.com/JacobJNilsson/simple-factory/internal/launcher"
	"github.com/JacobJNilsson/simple-factory/internal/loginpath"
	"github.com/JacobJNilsson/simple-factory/internal/mux"
	"github.com/JacobJNilsson/simple-factory/internal/pause"
	"github.com/JacobJNilsson/simple-factory/internal/process"
	"github.com/JacobJNilsson/simple-factory/internal/prompts"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/provider/harness"
	"github.com/JacobJNilsson/simple-factory/internal/registration"
	"github.com/JacobJNilsson/simple-factory/internal/safegit"
	"github.com/JacobJNilsson/simple-factory/internal/server"
	"github.com/JacobJNilsson/simple-factory/internal/sessiontmp"
	"github.com/JacobJNilsson/simple-factory/internal/starthook"
	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/taskcheck"
	"github.com/JacobJNilsson/simple-factory/internal/workspace"
	"golang.org/x/term"
)

const (
	// tickEvery is the pause between the engine's ticks.
	tickEvery = 2 * time.Second
	// probeTimeout limits how long up waits for one answer from the socket.
	probeTimeout = 2 * time.Second
	// logName is the log file of the sfy process, inside the factory folder.
	logName = "sfy.log"
)

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

func socket(home string) string { return filepath.Join(home, config.SocketName) }

// parts is what Serve and Command both build from the config.
type parts struct {
	home string
	// layers are the folders of the factory's definition, lowest first, as config.Layers returns them.
	layers   []string
	cfg      config.Config
	proc     process.Process
	bin      string
	mux      mux.Mux
	whoami   func() (string, error)
	launcher launcher.Launcher
	// tempDirs are the temporary folders that launcher gives to workers and reviewers.
	tempDirs sessiontmp.Folders
	// reports are the report sockets that launcher opens. Serve connects them to the engine.
	reports *server.ReportSockets
	// move moves the factory folder from the old name of the lead to the new one, as moveToLead does.
	move func() error
	// agentPrefix is agent_prefix with the user's home folder filled in. Its zero value adds nothing.
	agentPrefix agentprefix.Prefix
	// envWarner takes the launcher's warnings, and newEngine connects it to the lead.
	envWarner *envWarner
}

// stdioIsTerminal reports whether both stdin and stdout of sfy are a terminal.
func stdioIsTerminal() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

// execInPlace changes into dir and replaces the sfy process with argv. It returns only when one of the two fails.
func execInPlace(dir string, argv []string) error {
	if err := os.Chdir(dir); err != nil {
		return err
	}
	return syscall.Exec(argv[0], argv, os.Environ())
}

// templateNames builds the {factory}, {agent} and {kind} values for the session names that templates receive.
// A name that is neither sfy's own nor a task session is the lead's recorded address, so it reads as the lead.
func templateNames(prefix string, p process.Process) mux.Names {
	factory := strings.TrimSuffix(prefix, "-")
	if factory == "" {
		factory = "default"
	}
	agent := func(session string) (string, string) {
		name, ok := strings.CutPrefix(session, prefix)
		if !ok {
			return leadSession, leadSession
		}
		switch {
		case protocol.AgentName(name) == leadSession:
			return name, leadSession
		case name == serveSession:
			return name, "process"
		}
		if s, ok := p.ParseSession(name); ok {
			if s.Reviewer {
				return name, "reviewer"
			}
			return name, "worker"
		}
		return leadSession, leadSession
	}
	return mux.Names{Factory: factory, Agent: agent}
}

func newParts(env func(string) string) (parts, error) {
	home := config.Home(env)
	cfg, proc, err := loadDefinition(home, env("HOME"))
	if err != nil {
		return parts{}, err
	}
	bin, err := runningBinary()
	if err != nil {
		return parts{}, err
	}
	prefix := config.Prefix(home, env)
	m, err := launcher.Mux(cfg, home, templateNames(prefix, proc))
	if err != nil {
		return parts{}, err
	}
	// Registered sits inside Prefixed, so a recorded address stays as the terminal tool printed it.
	// The move asks the plain set, because the old terminal name has the prefix and no recorded address.
	move := func() error { return moveToLead(home, prefix, m.Alive) }
	m = mux.Prefixed(mux.Registered(m, prefix+leadSession, leadAddressPath(home), leadGone(home), registration.Path(home), registration.PidPath(home)), prefix)
	who, _ := m.(mux.Whoamier)
	layers, err := config.Layers(home, env("HOME"))
	if err != nil {
		return parts{}, err
	}
	adapters := harness.Adapters(cfg, home, bin, layers)
	if err := checkRegistered(cfg, proc, harness.Clients()); err != nil {
		return parts{}, err
	}
	agentPrefix := agentprefix.New(cfg.AgentPrefix, env("HOME"))
	tempDirs := sessiontmp.Folders{Home: home, Root: config.TempRoot(env("HOME"))}
	log := logAppender{path: filepath.Join(home, logName)}
	warner := &envWarner{home: home, log: log}
	reports := server.NewReportSockets(home, log)
	// Scripted sits outside Prefixed, so it gets the plain session name that the session folder has.
	l := launcher.WithAdapters(mux.Scripted(m, filepath.Join(home, "sessions")), launcher.Options{
		Warn:      warner.warn,
		Home:      home,
		Layers:    layers,
		QuickList: cfg.QuickList,
		Bin:       bin,
		PassEnv:   cfg.PassEnv,
		Adapters:  adapters, Fallback: cfg.Provider, LeadWait: cfg.LeadStartTimeout, Prefix: agentPrefix,
		Log:      log,
		TempDirs: tempDirs,
		Reports:  reports,
	})
	return parts{tempDirs: tempDirs, reports: reports, home: home, layers: layers, cfg: cfg, proc: proc, bin: bin, mux: m, whoami: who.Whoami, move: move, launcher: l, agentPrefix: agentPrefix, envWarner: warner}, nil
}

// loadDefinition loads the settings and the task process, and refuses a process that the engine cannot run.
// It also refuses a process that removes the position of an open task, so sfy restart keeps the old process running.
func loadDefinition(home, userHome string) (config.Config, process.Process, error) {
	cfg, proc, err := config.LoadProcess(home, userHome)
	if err != nil {
		return cfg, proc, err
	}
	sources, err := config.Sources(home, userHome)
	if err != nil {
		return cfg, proc, err
	}
	if err := harness.Check(cfg, proc, home, sources); err != nil {
		return cfg, proc, err
	}
	if err := engine.Runnable(proc); err != nil {
		return cfg, proc, err
	}
	layers, err := config.Layers(home, userHome)
	if err != nil {
		return cfg, proc, err
	}
	if err := checkPrompts(proc, layers); err != nil {
		return cfg, proc, err
	}
	tasks, err := store.Files(home).Tasks()
	if err != nil {
		return cfg, proc, err
	}
	open := map[string]process.Position{}
	for _, t := range tasks {
		if t.Open() {
			open[t.ID] = t.Position()
		}
	}
	return cfg, proc, proc.Validate(open)
}

// agentPrompts returns the prompt names of the claude agents that sfy config does not list already, sorted.
func agentPrompts(proc process.Process) []string {
	var names []string
	for _, a := range proc.Agents {
		if !a.Role().RunsSession() {
			continue
		}
		for _, name := range []string{a.Prompt, a.RepoPrompt} {
			if name != "" && !slices.Contains(promptKinds, name) && !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	return names
}

// checkPrompts refuses a claude agent whose prompt or repo_prompt no layer has and sfy has no default for, so its session could not start.
func checkPrompts(proc process.Process, layers []string) error {
	var errs []error
	for _, name := range agentPrompts(proc) {
		has, err := prompts.Has(name, layers)
		if err == nil && !has {
			err = &prompts.MissingError{Name: name}
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// checkHarnesses refuses what checkRegistered refuses, and a provider whose client cannot run a lead.
// sfy up, sfy restart and sfy config run it. Other commands of a running factory do not.
func checkHarnesses(cfg config.Config, proc process.Process, clients map[string]harness.Client) error {
	if err := checkRegistered(cfg, proc, clients); err != nil {
		return err
	}
	if clients[cfg.Provider].Lead {
		return nil
	}
	leads := slices.DeleteFunc(slices.Sorted(maps.Keys(clients)), func(name string) bool { return !clients[name].Lead })
	return &harnessError{Key: providerKey, Harness: cfg.Provider, NoLead: true, Names: leads}
}

// checkRegistered refuses a provider key or a session agent whose harness has no client.
// With repo_settings = false, it also refuses a harness whose client cannot leave out the settings of a repo.
func checkRegistered(cfg config.Config, proc process.Process, clients map[string]harness.Client) error {
	registered := slices.Sorted(maps.Keys(clients))
	if _, ok := clients[cfg.Provider]; !ok {
		return &harnessError{Key: providerKey, Harness: cfg.Provider, Names: registered}
	}
	for _, name := range slices.Sorted(maps.Keys(proc.Agents)) {
		a := proc.Agents[name]
		if a.Role().RunsSession() {
			if _, ok := clients[a.Harness]; !ok {
				return &harnessError{Key: "agents." + name, Harness: a.Harness, Names: registered}
			}
		}
	}
	if !cfg.LeavesOutRepoSettings() {
		return nil
	}
	for _, h := range append(sessionHarnesses(proc), cfg.Provider) {
		if !clients[h].LeavesOutRepoSettings {
			able := slices.DeleteFunc(registered, func(name string) bool { return !clients[name].LeavesOutRepoSettings })
			return &harnessError{Key: repoSettingsKey, Harness: h, Names: able}
		}
	}
	return nil
}

const (
	providerKey     = "provider"
	repoSettingsKey = "repo_settings"
)

// harnessError reports a key that names a harness which sfy cannot use there.
type harnessError struct {
	// Key is provider, repo_settings, or agents.<name> for an agent of the process.
	Key, Harness string
	// NoLead is true when Harness has a client that cannot run the lead.
	NoLead bool
	// Names lists the registered harnesses. With NoLead or the key repo_settings, it lists those that can do what the key asks.
	Names []string
}

func (e *harnessError) Error() string {
	switch {
	case e.NoLead:
		return fmt.Sprintf("config: provider %q cannot run a lead. Set provider to %s, and set harness in an [agents.<name>] table to run that agent on %s", e.Harness, strings.Join(e.Names, " or "), e.Harness)
	case e.Key == repoSettingsKey:
		return fmt.Sprintf("config: the harness %q cannot run a session with repo_settings = false. Remove the key, or use only %s", e.Harness, strings.Join(e.Names, " or "))
	case e.Key == providerKey:
		return fmt.Sprintf("config: provider %q has no adapter. sfy has an adapter for %s", e.Harness, strings.Join(e.Names, ", "))
	}
	return fmt.Sprintf("process: %s names the harness %q, which has no adapter. sfy has an adapter for %s", e.Key, e.Harness, strings.Join(e.Names, ", "))
}

// sessionHarnesses returns the harnesses of the agents of proc that run a session, sorted and each one once.
func sessionHarnesses(proc process.Process) []string {
	var names []string
	for _, a := range proc.Agents {
		if a.Role().RunsSession() {
			names = append(names, a.Harness)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// logAppender appends to sfy.log on each write, so a plain sfy and sfy serve both log without holding the file open.
type logAppender struct{ path string }

func (l logAppender) Write(p []byte) (int, error) {
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return 0, err
	}
	n, err := f.Write(p)
	return n, errors.Join(err, f.Close())
}

// Serve runs the sfy process until ctx ends. It logs to stderr and to sfy.log in the factory folder.
// A fatal error also goes to sfy.log, because the multiplexer pane may close before anyone reads stderr.
func Serve(ctx context.Context, env func(string) string, stderr io.Writer, release string) error {
	home := config.Home(env)
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	logFile, err := os.OpenFile(filepath.Join(home, logName), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = logFile.Close() }()
	// The file comes first, because MultiWriter stops at the first failing writer and a closed pane makes stderr fail.
	log := io.Writer(io.MultiWriter(logFile, stderr))
	// A detached process has stderr in sfy.log, so a second copy would repeat each line.
	if env(headlessEnv) != "" {
		log = logFile
	}
	err = serve(ctx, env, log, release)
	if err != nil {
		_, _ = fmt.Fprintf(logFile, "%s fatal: %v\n", time.Now().Format(time.RFC3339), err)
	}
	return err
}

func serve(ctx context.Context, env func(string) string, log io.Writer, release string) error {
	// sfy checks its own folders before it starts anything, so a link stops sfy before any session or check runs.
	lock, err := lockFolders(config.Home(env))
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	p, err := newParts(env)
	if err != nil {
		return err
	}
	// The move comes before the socket listens, so no command finds the lead under a half-moved name.
	if err := p.move(); err != nil {
		return err
	}
	if err := checkSocketPath(socket(p.home)); err != nil {
		return err
	}
	d, err := buildDefinition(p.cfg, p.proc, p.layers)
	if err != nil {
		return err
	}
	if err := writeDefinition(p.home, d); err != nil {
		return err
	}
	// A failed check does not stop sfy. Each session start repeats it and reports the cause.
	// It runs in the background, because the trial run of bwrap may be slow.
	go func() {
		for _, h := range sessionHarnesses(p.proc) {
			if err := engine.Safely(func() error { return p.launcher.Preflight(h, "worker") }); err != nil {
				_, _ = fmt.Fprintf(log, "%s warning: %v\n", time.Now().Format(time.RFC3339), err)
			}
		}
	}()
	// Sessions that started under an older sfy have no token, and restart keeps them running.
	if err := (identity.Folder{Home: p.home}).IssueLegacy(); err != nil {
		return err
	}
	ws := workspace.NewPrefixed(p.home, config.Prefix(p.home, env))
	ws.SetLog(log)
	eng := newEngine(p, ws)
	eng.SetLog(log)
	eng.SetRepoConfig(repoConfig(p.cfg, p.home, env))
	eng.SetChecker(checker(ctx, p, env("HOME")))
	eng.SetProcess(p.proc)
	eng.SetShareDenied(func() []string { return hiddenReads(p, env("HOME")) })
	eng.SetRegistration(registration.Folder{Home: p.home})
	eng.SetLead(options{home: p.home, layers: p.layers, dir: config.WorkFolder(p.home), config: p.cfg, launcher: p.launcher}.newLead())
	eng.SetNotesFile(filepath.Join(p.home, "notes.md"))
	eng.SetAuth(identity.Folder{Home: p.home})
	eng.SetTempDirs(p.reports.TempDirs(p.tempDirs))
	eng.SetFactories(machine{home: p.home, env: env})
	eng.SetMachineSlots(machine{home: p.home, env: env})
	eng.SetStartHook(startHook(p, env))
	name, _ := config.Describe(p.home, env)
	eng.SetPause(func() (pause.Pause, bool) { return pause.Read(p.home, env("HOME"), name) })
	eng.SetMayPauseOthers(func() bool { return pause.MayPauseOthers(p.home) })
	if err := startDrops(eng, drop.Folder{Home: p.home}, log); err != nil {
		return err
	}
	takeOver(eng, log)
	// The sweep of takeOver comes first, so no socket opens in a folder that it sets aside.
	p.reports.Start(eng)
	serveErr := server.Serve(ctx, lock, socket(p.home), eng, tickEvery, log, release)
	p.reports.Shutdown()
	// No request or tick runs now, so the held texts of the lead are final.
	return errors.Join(serveErr, eng.HandOverTexts())
}

// takeOver does what an earlier sfy process left to do. A failure goes to the log and does not stop sfy.
func takeOver(eng *engine.Engine, log io.Writer) {
	if err := eng.RenewPushNotes(); err != nil {
		_, _ = fmt.Fprintf(log, "%s push notes: %v\n", time.Now().Format(time.RFC3339), err)
	}
	if err := eng.SweepTempDirs(); err != nil {
		_, _ = fmt.Fprintf(log, "%s temporary folders: %v\n", time.Now().Format(time.RFC3339), err)
	}
}

// startHook returns the hook of start_hook, or nil without the setting.
// CONTRACT: engine.Engine.SetStartHook takes an engine.StartHook.
func startHook(p parts, env func(string) string) engine.StartHook {
	if p.cfg.StartHook == "" {
		return nil
	}
	name, _ := config.Describe(p.home, env)
	return starthook.Hook{Command: p.cfg.StartHook, Factory: name, Home: p.home}
}

// startDrops creates the folders that senders write, removes old records, and takes the drops that arrived while sfy was down.
// Only a folder that cannot be created stops the start. Any other failure goes to the log, and the next tick tries again.
func startDrops(eng *engine.Engine, f drop.Folder, log io.Writer) error {
	if err := f.Prepare(); err != nil {
		return err
	}
	eng.SetDrops(f)
	for _, err := range []error{f.Prune(time.Now()), eng.PickUpDrops()} {
		if err != nil {
			_, _ = fmt.Fprintf(log, "%s drops: %v\n", time.Now().Format(time.RFC3339), err)
		}
	}
	return nil
}

// ownFolderError reports a path of one of sfy's own folders that holds a link or a file, so sfy cannot trust the folder.
type ownFolderError struct{ path string }

func (e *ownFolderError) Error() string {
	return fmt.Sprintf("%s must be a folder, not a link or a file. Move it away and start sfy again", e.path)
}

// ensureFolder creates the folder dir with mode 0700, or sets an existing folder to that mode.
// A link could point the path at a folder that agents can write or read, so a link or a file stops sfy.
func ensureFolder(dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return &ownFolderError{path: dir}
	}
	return os.Chmod(dir, 0o700)
}

// lockFolders checks the private folder of the factory folder home, takes the lock of home, and then clears sfy's git folder.
// The lock comes before the clear, so a second sfy process cannot clear the git folder that the running one uses.
func lockFolders(home string) (*server.HeldLock, error) {
	if err := ensureFolder(filepath.Join(home, config.PrivateFolder)); err != nil {
		return nil, err
	}
	lock, err := server.Lock(home)
	if err != nil {
		return nil, err
	}
	if err := clearGitFolder(home); err != nil {
		_ = lock.Close()
		return nil, err
	}
	return lock, nil
}

// clearGitFolder makes sfy's own git folder as ensureFolder does, and removes everything that an earlier sfy process left in it.
func clearGitFolder(home string) error {
	dir := safegit.Folder(home)
	if err := ensureFolder(dir); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// hiddenReads returns the folders of sfy that hold tokens, the lead's files and the sessions' temporary files.
// They are the sessions and private folders of the factory folder of p, then the folders of config.HiddenFolders.
func hiddenReads(p parts, userHome string) []string {
	hidden := []string{filepath.Join(p.home, "sessions"), filepath.Join(p.home, config.PrivateFolder)}
	for _, f := range config.HiddenFolders(userHome) {
		if !slices.Contains(hidden, f) {
			hidden = append(hidden, f)
		}
	}
	return hidden
}

// checker returns the runner of task checks. It has the sandbox paths of a worker, and it also hides the sfy socket and the folders of hiddenReads.
func checker(ctx context.Context, p parts, userHome string) taskcheck.Runner {
	deny := append(hiddenReads(p, userHome), socket(p.home))
	hidden := slices.Clone(deny)
	deny = append(deny, p.cfg.DenyRead...)
	return taskcheck.Runner{
		Ctx: ctx, Timeout: p.cfg.CheckTimeout, Home: p.home,
		Sandbox: taskcheck.Sandbox{DenyRead: deny, AllowWrite: p.cfg.AllowWrite, UserHome: userHome},
		Hidden:  hidden,
		Prefix:  p.agentPrefix,
	}
}

// socketPathError reports a socket path that is too long to bind.
type socketPathError struct {
	path string
	max  int
}

func (e *socketPathError) Error() string {
	return fmt.Sprintf("the socket path %s has %d bytes, and this system allows %d at most. Set SFY_HOME to a shorter path, or start the factory in a folder with a shorter name", e.path, len(e.path), e.max)
}

// checkSocketPath fails when the socket path is too long to bind.
func checkSocketPath(path string) error {
	limit := server.SocketPathLimit()
	if len(path) >= limit {
		return &socketPathError{path: path, max: limit - 1}
	}
	return nil
}

// Mode holds the flags of sfy up.
type Mode struct {
	// Headless starts only the sfy process, detached, as sfy up --headless does.
	Headless bool
	// NewFactory makes a factory in a folder whose factories all have other name prefixes, as sfy up --new-factory does.
	NewFactory bool
	// With holds the folders of each --with of sfy up, lowest first.
	With []string
}

// Command runs a plain sfy for the factory folder that env names.
func Command(environ []string, env func(string) string, stdout, stderr io.Writer, mode Mode) error {
	env, err := factoryEnv(env, os.Getwd, stderr, !mode.NewFactory, mode.With...)
	if err != nil {
		return err
	}
	o, err := newOptions(environ, env, stdout, stderr)
	if err != nil {
		return err
	}
	if err := checkHarnesses(o.config, o.proc, harness.Clients()); err != nil {
		return err
	}
	warnOldNames(o.warn, o.home, env("HOME"))
	warnSkipped(o.warn, o.home, env("HOME"))
	warnIgnoredBases(o.warn, o.home, env("HOME"))
	if mode.Headless {
		o.headless = true
		return runHeadless(o)
	}
	return run(o)
}

// warnOldNames prints one warning line for each old name that the factory home still uses. A failure is a warning too and never stops sfy.
func warnOldNames(warn io.Writer, home, userHome string) {
	lines, err := config.OldNames(home, userHome)
	if err != nil {
		_, _ = fmt.Fprintln(warn, "sfy: warning: no check of old names: "+err.Error())
	}
	for _, line := range lines {
		_, _ = fmt.Fprintln(warn, "sfy: warning: "+line)
	}
}

// factoryEnv returns env with SFY_HOME set to the factory that sfy up starts in the current folder.
// SFY_HOME wins. The user's home folder and a folder with no factory above it work as the rules say:
// the first gets the default factory, and the second gets a new factory in the factories folder.
// The factory has the name prefix of SFY_NAME_PREFIX, and the user's home folder has no factory with a name prefix.
// With refuse, a command without a name prefix takes the factory that config.PickFactory chooses,
// and a command with one fails with an otherPrefixError in a folder whose factories all have other name prefixes.
// Without refuse, it creates the factory there and prints one line to note that names the other factory folder.
// The folders of with become bases of the factory, as sfy up --with says. A new factory also gets those of the machine's key with.
func factoryEnv(env func(string) string, getwd func() (string, error), note io.Writer, refuse bool, with ...string) (func(string) string, error) {
	if home := env("SFY_HOME"); home != "" {
		dirs, err := wantedBases(env("HOME"), home, "", with)
		if err != nil {
			return nil, err
		}
		return env, listBases(home, dirs, note)
	}
	p, err := lookPlace(env, getwd)
	if err != nil {
		return nil, err
	}
	if refuse && p.prefix == "" && !p.inHome {
		if p.found, err = config.PickFactory(env("HOME"), p.cwd); err != nil {
			return nil, err
		}
	}
	return placeEnv(env, p, note, refuse, with...)
}

// placeEnv returns env with SFY_HOME set to the factory that p finds, as factoryEnv says, and creates it where p finds none.
func placeEnv(env func(string) string, p place, note io.Writer, refuse bool, with ...string) (func(string) string, error) {
	userHome := env("HOME")
	state := config.DefaultHome(userHome)
	switch {
	case !p.inHome:
		if refuse {
			if err := p.refusal(); err != nil {
				return nil, err
			}
		}
		state = p.found
	case p.prefix != "":
		return nil, &config.NoFactoryError{Prefix: p.prefix}
	}
	// The check of the bases comes first, so a refused folder leaves no new factory.
	dirs, err := wantedBases(userHome, state, p.cwd, with)
	if err != nil {
		return nil, err
	}
	if state == "" {
		if state, err = createFactory(userHome, p, note); err != nil {
			return nil, err
		}
	}
	if err := listBases(state, dirs, note); err != nil {
		return nil, err
	}
	return func(key string) string {
		if key == "SFY_HOME" {
			return state
		}
		return env(key)
	}, nil
}

// createFactory creates the factory folder of the place p, and names on note another factory of the folder.
func createFactory(userHome string, p place, note io.Writer) (string, error) {
	state, err := config.CreateFactory(userHome, p.cwd, p.prefix)
	if err != nil {
		return "", err
	}
	if len(p.others) > 0 {
		_, _ = fmt.Fprintf(note, "sfy: this folder has another factory at %s. This command made its own, %s.\n", p.others[0], state)
	}
	return state, nil
}

// Restart runs sfy restart for the factory folder that env names. The operator and the lead may run it.
// With update set, it upgrades through brew or from the newest GitHub release before it reads the config, and restarts only when that succeeds.
// version is the running sfy version, which the release update compares with the newest tag.
// The upgraded binary then reads the config, because a config written for the new version can fail the old one.
// With headless set, the new sfy process runs detached and no lead starts, as sfy restart --headless says.
func Restart(environ []string, env func(string) string, stdout, stderr io.Writer, version string, update, headless bool) error {
	return restartWith(systemUpdater(version), environ, env, stdout, stderr, update, headless)
}

func restartWith(u updater, environ []string, env func(string) string, stdout, stderr io.Writer, update, headless bool) error {
	if !mayRestart(env("SFY_AGENT")) {
		return ErrNotAllowed
	}
	if err := checkRestartFactory(env, os.Getwd); err != nil {
		return err
	}
	if update {
		return u.updateAndRestart(environ, stdout, stderr, headless)
	}
	o, err := newOptions(environ, env, stdout, stderr)
	if err != nil {
		return err
	}
	if err := checkHarnesses(o.config, o.proc, harness.Clients()); err != nil {
		return err
	}
	o.headless = headless
	warnOldNames(o.warn, o.home, env("HOME"))
	warnSkipped(o.warn, o.home, env("HOME"))
	warnIgnoredBases(o.warn, o.home, env("HOME"))
	return restart(o)
}

func newOptions(environ []string, env func(string) string, stdout, stderr io.Writer) (options, error) {
	p, err := newParts(env)
	if err != nil {
		return options{}, err
	}
	sock := socket(p.home)
	if err := checkSocketPath(sock); err != nil {
		return options{}, err
	}
	servePassEnv, err := config.ServePassEnv(p.home, env("HOME"))
	if err != nil {
		return options{}, err
	}
	// newParts refused a provider with no client.
	client, _ := harness.Lookup(p.cfg.Provider)
	return options{
		home: p.home, layers: p.layers, dir: config.WorkFolder(p.home), config: p.cfg, servePassEnv: servePassEnv, proc: p.proc, bin: p.bin, environ: environ,
		loginPath: func(ctx context.Context) ([]string, error) { return loginpath.Entries(ctx, environ) },
		mux:       p.mux, launcher: p.launcher, move: p.move, warn: stderr, spawn: spawnDetached, brew: runBrew, whoami: p.whoami, exec: execInPlace, terminal: stdioIsTerminal,
		session: func() string { return client.Session(env) },
		answers: func() bool { return server.Ping(sock, probeTimeout) == nil },
		call:    func(req protocol.Request) (protocol.Answer, error) { return server.Call(sock, req) },
		wait:    10 * time.Second, poll: 100 * time.Millisecond, out: stdout,
	}, nil
}

// repoConfig returns the lookup of the per-repo config of the factory with the factory folder home:
// the .sfy folders and .sfy.toml files from a repo folder up to the walk of the factory's working folder, on top of cfg.
func repoConfig(cfg config.Config, home string, env func(string) string) func(folder string) (config.Config, error) {
	work := config.WorkFolder(home)
	return func(folder string) (config.Config, error) {
		return config.ForRepo(cfg, env("HOME"), work, folder)
	}
}
