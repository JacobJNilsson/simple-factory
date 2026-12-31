// Package engine runs sfy's commands and moves tasks between states.
// It does no I/O of its own and reaches the world through the interfaces below.
package engine

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/drop"
	"github.com/JacobJNilsson/simple-factory/internal/engine/delivery"
	"github.com/JacobJNilsson/simple-factory/internal/engine/hookqueue"
	"github.com/JacobJNilsson/simple-factory/internal/engine/wakecap"
	"github.com/JacobJNilsson/simple-factory/internal/pause"
	"github.com/JacobJNilsson/simple-factory/internal/process"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/session"
	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// Launcher controls agent sessions in terminal panes.
type Launcher interface {
	Start(session.Spec) error
	// Resumes reports whether the start of the spec continues a recorded conversation.
	Resumes(session.Spec) bool
	Send(name, text string) error
	Alive(name string) (bool, error)
	// Ready reports whether the latest start of the session of name proved that it runs.
	Ready(name string) bool
	Stop(name string) error
	Notify(name, text string) error
	// Escape presses the Escape key in the session of name.
	Escape(name string) error
	// RefusedCommand reports whether the lead's agent CLI ends or replaces its conversation on the slash command name.
	RefusedCommand(name string) bool
}

// Registration tells whether an agent session registered itself as the lead, which sfy did not start.
type Registration interface {
	Registered() bool
}

// Workspaces creates and removes the folder of a task.
type Workspaces interface {
	// Prepare fixes the branch and lease of a task and makes its folder when Dir is empty.
	// It returns the branch and lease it fixed even on an error, so that the engine can record them.
	Prepare(task.Task) (task.Prepared, error)
	// Reserve fixes the branch, lease and push URL as Prepare does, and creates a new branch but no folder.
	Reserve(task.Task) (task.Prepared, error)
	// FetchBranch moves the local task branch to sha from the push URL, unless a worktree holds it or a local commit would get lost.
	// A branch whose tip is replace holds no commit to keep.
	FetchBranch(t task.Task, sha, replace string) error
	// AdvanceBranch moves the local task branch to sha from the push URL, only when sha holds every commit of that branch.
	AdvanceBranch(t task.Task, sha string) error
	// BranchOf returns the recorded branch, or the legacy name of a started task with a repo, or "".
	BranchOf(task.Task) string
	Remove(task.Task) error
	// HoldsWork reports whether the task's workspace holds work that Remove would delete.
	HoldsWork(task.Task) (bool, error)
	// RemoteBranch checks the task's existing branch and returns its sha on the remote.
	// It refuses a repo with no origin, a branch the remote lacks, and the default branch.
	RemoteBranch(task.Task) (sha string, err error)
	// ConfirmRemote checks url and returns the sha of the task's branch at url, or "" when url lacks the branch.
	ConfirmRemote(t task.Task, url string) (sha string, err error)
	// HasRemote reports whether the task's repo has a remote to push to. A repo that exists only locally has none.
	HasRemote(task.Task) (bool, error)
	// RepoFolder returns the folder that a task on repo belongs to, which exists after the first clone.
	RepoFolder(repo string) string
	// GitFolder returns the git folder of the task's worktree after it checks the workspace's git link against the task's repo.
	// It returns "" for a task with no repo.
	GitFolder(task.Task) (string, error)
	// GitWritePaths returns the git folders that a commit in the task's worktree writes, after the check of GitFolder.
	GitWritePaths(task.Task) ([]string, error)
	// Integrate rebases the task branch onto the repo's default branch, fast-forwards the default branch, and pushes it to the recorded push URL when the repo has a remote.
	// It returns a *workspace.NoPushURLError for a repo with a remote and a task without a record, and a *safegit.GitFileError for a git link of another repo.
	Integrate(task.Task) error
}

// Clock tells the time.
type Clock interface {
	Now() time.Time
}

// Engine handles commands. The mutex keeps a command's reads and writes together.
// It is held across slow Start and Stop calls, so one command runs at a time, except while a woken lead starts.
type Engine struct {
	st  store.Store
	l   Launcher
	w   Workspaces
	cfg config.Config
	c   Clock
	// repoConfig returns the config for a repo folder. It adds the per-repo files to cfg.
	repoConfig func(folder string) (config.Config, error)

	log io.Writer
	// logMu guards the writes to log, because logf may run without mu.
	logMu sync.Mutex
	reg   Registration
	auth  Authenticator
	// tempDirs is nil when sfy manages no temporary folders.
	tempDirs TempDirs
	mu       sync.Mutex
	counter  int
	// inTick is true while Tick runs.
	inTick bool
	// tickList holds what the last load of the running tick read, until a task write.
	tickList []task.Task
	// sess starts, stops and checks sessions, and holds what sfy knows of each one.
	sess *sessions
	// notes gives notes to sessions and tracks when they may take one.
	notes *delivery.Delivery
	// started is when New built the engine.
	started time.Time
	// restartTyped holds the agents that need no more restart line.
	restartTyped map[string]bool
	// startFails counts the failed starts in a row of each task.
	startFails map[string]int
	// cleanupRetries holds, for each task whose cleanup retry failed, the backoff state of the retries.
	cleanupRetries map[string]*cleanupRetry
	// depNoted holds the "task>dependency" pairs for which sfy told the lead that the dependency is cancelled.
	depNoted map[string]bool
	// slotWait holds when sfy first saw each ready queued task without a free slot, in memory only.
	slotWait map[string]time.Time
	// pause reads the pause of the factory. Without it, the factory is never paused.
	pause func() (pause.Pause, bool)
	// mayPauseOthers reports whether the operator lets the lead pause other factories.
	mayPauseOthers func() bool
	// pausedShown is the pause that status.md shows, so a tick rewrites it after a pause or a resume.
	pausedShown bool
	// startHook may hold a queued task back. Without it, every ready task starts when a slot is free.
	startHook StartHook
	// hookWaits holds when the start hook last told each task to wait, in memory only.
	hookWaits map[string]time.Time
	// hookLogged holds when sfy last logged a failed start hook call of each task.
	hookLogged map[string]time.Time
	// queueNote is the slot note of the current queue.
	queueNote store.QueueNote
	// queueChecked is true after the first tick that looked at the queue.
	queueChecked bool
	// blockNoted holds the reminders that sfy sent the lead for each task's open blocked report, in memory only.
	blockNoted map[string]blockNoted
	// machine counts the active tasks of the other factories. Without it, max_workers_machine does not apply.
	machine MachineSlots
	// countTold is true after sfy told the lead that it cannot count the machine's active tasks, until a count works again.
	countTold bool
	// ck runs the check commands of tasks. Without it, a task with a check goes to review at once.
	ck Checker
	// checking holds the check that runs for each task, in memory only.
	checking map[string]checkRun
	// checkSeq numbers the checks, so the result of a dropped check is never taken for a later one.
	checkSeq int
	// down is true after sfy down stopped the sessions. The server then ends the sfy process.
	down atomic.Bool
	// factories reaches the other factories on this machine. Without it, sends to other factories and relays fail.
	factories Factories
	// drops is the drop folder that programs with no session write to. Without it, the engine reads no drops.
	drops *drop.Folder
	// proc is the task process, which decides the agent that comes after each one.
	proc process.Process
	// shareHidden returns the folders of sfy that no shared file may come from. It is nil until SetShareDenied.
	shareHidden func() []string
	// wakeCap holds the sessions that the next tick may wake, and the recent wakes that wake.max_per_hour counts.
	wakeCap *wakecap.Wakes
	// hooks holds the hook reports that wait for the next holder of mu.
	hooks *hookqueue.Queue
	// applying is true from the start of a background applier until it finds no report left.
	applying atomic.Bool
	// runApplier runs the applier of hook reports. New runs it in a new goroutine.
	runApplier func(func())
	// lead gives the spec of a lead wake. Without it, the lead never wakes.
	lead LeadSpecs
	// background runs slow work outside the lock, such as a lead start, so it blocks no command or tick.
	background func(func())
	// leadStarting is true from a lead wake until its start returns, so no second wake starts a second lead.
	leadStarting bool
	// notesFile is the lead's notes.md. Empty means sfy never counts its lines.
	notesFile string
	// notesNoted is when sfy last told the lead that notes.md is too long, in memory only.
	notesNoted time.Time
	toLead     leadTexts
}

// lock takes e.mu and applies the waiting hook reports, so its caller sees every report that arrived before.
// Every method of the engine takes e.mu through here.
func (e *Engine) lock() {
	e.mu.Lock()
	e.applyHooks()
}

// SetNotesFile tells the engine where the lead's notes.md is, so it can tell the lead when the file grows too long.
func (e *Engine) SetNotesFile(path string) {
	e.lock()
	defer e.mu.Unlock()
	e.notesFile = path
}

// LeadSpecs gives the engine the spec that starts the lead again.
type LeadSpecs interface {
	// WakeSpec returns the spec of a lead wake. The engine calls it under its lock, so it must not call the engine.
	WakeSpec() (session.Spec, error)
}

// SetLead sets where the engine gets the spec of a lead wake. Without it, the lead never wakes.
func (e *Engine) SetLead(l LeadSpecs) {
	e.lock()
	defer e.mu.Unlock()
	e.lead = l
}

// SetBackground sets how the engine runs slow work outside its lock. New runs each call in a new goroutine.
func (e *Engine) SetBackground(run func(func())) {
	e.lock()
	defer e.mu.Unlock()
	e.background = run
}

// SetLog makes the engine write one line to w for each note it types, for each unread agent it skips as not alive,
// and for each refused command and each accepted report or verdict.
// Call it before Handle runs, because a hook report reads the log without the engine's lock.
func (e *Engine) SetLog(w io.Writer) {
	e.lock()
	defer e.mu.Unlock()
	e.log = w
}

// SetMayPauseOthers sets how the engine reads whether its lead may pause other factories.
func (e *Engine) SetMayPauseOthers(read func() bool) {
	e.lock()
	defer e.mu.Unlock()
	e.mayPauseOthers = read
}

// SetPause sets how the engine reads the pause of the factory.
// It writes status.md anew, because a resume that no sfy process saw leaves the pause in it.
func (e *Engine) SetPause(read func() (pause.Pause, bool)) {
	e.lock()
	defer e.mu.Unlock()
	e.pause = read
	_, e.pausedShown = e.paused()
	if err := e.refreshStatus(); err != nil {
		e.logf("cannot write the status: %v", err)
	}
}

// paused returns the pause of the factory, and reports whether there is one.
func (e *Engine) paused() (pause.Pause, bool) {
	if e.pause == nil {
		return pause.Pause{}, false
	}
	return e.pause()
}

// SetRepoConfig sets how the engine finds the config of a repo folder. Without it, every repo gets the global config.
func (e *Engine) SetRepoConfig(f func(folder string) (config.Config, error)) {
	e.lock()
	defer e.mu.Unlock()
	e.repoConfig = f
}

// SetShareDenied sets the func that returns the folders of sfy that no shared file may come from.
// sfy task share calls it each time, so the list holds a factory that someone creates later.
func (e *Engine) SetShareDenied(hidden func() []string) {
	e.lock()
	defer e.mu.Unlock()
	e.shareHidden = hidden
}

// configFor returns the config that applies to a task's repo.
func (e *Engine) configFor(t task.Task) (config.Config, error) {
	if e.repoConfig == nil {
		return e.cfg, nil
	}
	return e.repoConfig(e.w.RepoFolder(t.Repo))
}

// SetRegistration tells the engine where to find the registration of the lead. Without it, no agent counts as registered.
func (e *Engine) SetRegistration(r Registration) {
	e.lock()
	defer e.mu.Unlock()
	e.reg = r
}

// Authenticator decides who calls from the session tokens that the server's factory folder holds.
// It returns the session name that the request's caller proves, or an error that refuses the request.
type Authenticator interface {
	Authenticate(protocol.Caller) (agent string, err error)
	// DropEnvToken removes the token file of an ended session that an older sfy started with its token in SFY_TOKEN.
	DropEnvToken(name string) error
}

// dropEnvToken removes the env token of a session that ended, when an authenticator is set. A failure goes to the log only.
func (e *Engine) dropEnvToken(name string) {
	if e.auth == nil {
		return
	}
	if err := e.auth.DropEnvToken(name); err != nil {
		e.logf("removing the env token of %s failed: %v", name, err)
	}
}

// TempDirs removes the temporary folders of sessions.
type TempDirs interface {
	// SetAside takes the folder from the session of name and returns the call that deletes what is set aside.
	// The deletion can take long, so the engine makes it outside its lock.
	SetAside(name string) (func() error, error)
	// Sweep sets aside the folder of each session whose name keep refuses.
	Sweep(keep func(name string) bool) error
	// DeleteSetAside deletes what is due in every folder that is set aside, also one that no session of this factory had.
	// It can take long, as the deletion of SetAside can.
	DeleteSetAside() error
}

// SetTempDirs makes the engine remove the temporary folder of each session that ends.
func (e *Engine) SetTempDirs(d TempDirs) {
	e.lock()
	defer e.mu.Unlock()
	e.tempDirs = d
}

// dropTempDir sets aside the temporary folder of a session that ended, and deletes what is set aside in the background.
// A failure goes to the log only, so it stops no task.
func (e *Engine) dropTempDir(name string) {
	if e.tempDirs == nil {
		return
	}
	what := "removing the temporary folder of " + name
	deletion, err := e.tempDirs.SetAside(name)
	if err != nil {
		e.logf("%s failed: %v", what, err)
		return
	}
	e.deleteInBackground(what, deletion)
}

// deleteInBackground runs deletion outside the lock and logs its failure with what.
func (e *Engine) deleteInBackground(what string, deletion func() error) {
	e.background(func() { e.logBackground(what, Safely(deletion)) })
}

// SweepTempDirs sets aside the temporary folders of the sessions whose task has no workspace.
// It then deletes what is set aside, in the background, so it returns before the deletion ends.
// A crash, or a deletion that failed, leaves files in a folder that is set aside.
func (e *Engine) SweepTempDirs() error {
	e.lock()
	defer e.mu.Unlock()
	if e.tempDirs == nil {
		return nil
	}
	tasks, err := e.st.Tasks()
	if err != nil {
		return err
	}
	hasWorkspace := map[string]bool{}
	for _, t := range tasks {
		hasWorkspace[t.ID] = t.Dir != ""
	}
	err = e.tempDirs.Sweep(func(name string) bool {
		id, ok := e.proc.ParseSession(name)
		return ok && hasWorkspace[id.Task]
	})
	e.deleteInBackground("removing the temporary folders set aside", e.tempDirs.DeleteSetAside)
	return err
}

// SetAuth makes the engine take the caller's identity from the session token in each request.
// Without it, the engine trusts the name in the request.
// Call it before Handle runs, because a hook report reads the authenticator without the engine's lock.
func (e *Engine) SetAuth(a Authenticator) {
	e.lock()
	defer e.mu.Unlock()
	e.auth = a
}

// authenticate returns the request with the caller's name taken from the authenticator.
func (e *Engine) authenticate(req protocol.Request) (protocol.Request, error) {
	if e.auth == nil {
		return req, nil
	}
	name, err := e.auth.Authenticate(req.Caller)
	if err != nil {
		return req, err
	}
	req.Caller.Agent = name
	return req, nil
}

// registeredLead reports whether the lead is a session that registered itself.
func (e *Engine) registeredLead() bool { return e.reg != nil && e.reg.Registered() }

// logf writes one timestamped line to the log, when one is set.
func (e *Engine) logf(format string, args ...any) {
	if e.log != nil {
		e.logMu.Lock()
		defer e.logMu.Unlock()
		_, _ = fmt.Fprintf(e.log, "%s "+format+"\n", append([]any{e.c.Now().Format(time.RFC3339)}, args...)...)
	}
}

// New returns an Engine that works through the given store and interfaces.
// ch gives notes to sessions without typing. A nil ch means that every note is typed.
func New(st store.Store, l Launcher, ch delivery.Channel, w Workspaces, cfg config.Config, c Clock) *Engine {
	e := &Engine{st: st, l: l, w: w, cfg: cfg, c: c, startFails: map[string]int{}, cleanupRetries: map[string]*cleanupRetry{}, depNoted: map[string]bool{}, restartTyped: map[string]bool{}, slotWait: map[string]time.Time{}, hookWaits: map[string]time.Time{}, hookLogged: map[string]time.Time{}, checking: map[string]checkRun{}, proc: process.Default(), started: c.Now(),
		wakeCap:    wakecap.New(cfg.Wake.MaxPerHour),
		background: func(f func()) { go f() },
		hooks:      hookqueue.New(maxQueuedHooks),
		runApplier: func(apply func()) { go apply() }}
	e.sess = &sessions{
		l: l, cfg: cfg, proc: e.proc, logf: e.logf, hooks: e.hooks, now: c.Now, st: st,
		paused:        func() bool { _, paused := e.paused(); return paused },
		taskFile:      func(id string) (string, error) { return e.st.TaskFile(id) },
		sharedDir:     func(id string) (string, error) { return e.st.SharedDir(id) },
		sharedFiles:   func(id string) ([]store.SharedFile, error) { return e.st.SharedFiles(id) },
		branchOf:      func(t task.Task) string { return e.w.BranchOf(t) },
		repoFolder:    func(repo string) string { return e.w.RepoFolder(repo) },
		gitWritePaths: func(t task.Task) ([]string, error) { return e.w.GitWritePaths(t) },
		startingNotes: func(name string) { e.notes.Starting(name) },
		forgetNotes:   func(name string) { e.notes.Forget(name) },
		endNotes:      func(name string) { e.notes.Ended(name) },
		dropEnvToken:  e.dropEnvToken, dropTempDir: e.dropTempDir, agents: map[string]*agentState{}, ended: map[string]bool{}, gone: map[string]bool{},
	}
	grace := cfg.NoteFallbackAfter
	// A config without the setting, as tests build it, gets the default.
	if grace <= 0 {
		grace = config.DefaultNoteFallbackAfter
	}
	e.notes = delivery.New(delivery.Deps{
		Panes: l, Channel: ch, Mailbox: st, Now: func() time.Time { return c.Now() },
		NewID:      e.newID,
		Logf:       e.logf,
		Registered: e.registeredLead, Runs: e.runs, Gone: e.sess.isGone, Probe: e.sess.probeGone, Holds: e.holdsNotes,
		Paused: func(string) bool { _, paused := e.paused(); return paused },
		Resend: time.Duration(cfg.ResendMinutes) * time.Minute, Grace: grace,
		GaveUp: e.gaveUp,
	})
	return e
}

type kind string

const (
	operator kind = ""
	lead     kind = protocol.Lead
	worker   kind = "worker"
	reviewer kind = "reviewer"
)

func (k kind) label() string {
	if k == operator {
		return "the operator"
	}
	return "a " + string(k)
}

type handler func(e *Engine, req protocol.Request) (string, error)

// handlers holds the code of each command in protocol.Commands, keyed by the command name.
var handlers = map[string]handler{
	"task new":                (*Engine).taskNew,
	"task list":               (*Engine).taskList,
	"task show":               (*Engine).taskShow,
	"task edit":               (*Engine).taskEdit,
	"task share":              (*Engine).taskShare,
	"task queue":              (*Engine).taskQueue,
	"task cancel":             (*Engine).taskCancel,
	"task resume":             (*Engine).resume,
	"task feedback":           (*Engine).taskFeedback,
	"task complete":           (*Engine).taskComplete,
	"task integrate":          (*Engine).taskIntegrate,
	"task release":            (*Engine).taskRelease,
	"task push":               (*Engine).taskRelease,
	"task archive":            (*Engine).taskArchive,
	"task remote":             (*Engine).taskRemote,
	"claim take":              (*Engine).claimTake,
	"claim report":            (*Engine).claimReport,
	"claim return":            (*Engine).claimReturn,
	"down":                    (*Engine).downCommand,
	"send":                    (*Engine).send,
	"lead command":            (*Engine).leadCommand,
	"lead type":               (*Engine).leadType,
	"lead interrupt":          (*Engine).leadInterrupt,
	"unstick":                 (*Engine).unstick,
	"report done":             (*Engine).reportDone,
	"report blocked":          (*Engine).reportBlocked,
	"report progress":         (*Engine).reportProgress,
	"report pushed":           (*Engine).reportPushed,
	"verdict pass":            (*Engine).verdictPass,
	"verdict fail":            (*Engine).verdictFail,
	"inbox":                   (*Engine).inbox,
	"escalate":                (*Engine).escalate,
	"status":                  (*Engine).status,
	"hook turn-ended":         (*Engine).hookTurnEnded,
	"hook permission":         (*Engine).hookPermission,
	"hook idle":               (*Engine).hookIdle,
	"hook busy":               (*Engine).hookBusy,
	"hook took":               (*Engine).hookTook,
	"hook tool-done":          (*Engine).hookToolDone,
	"hook working":            (*Engine).hookWorking,
	"restarted":               (*Engine).restarted,
	"starting":                (*Engine).starting,
	protocol.RelayCommand:     (*Engine).relay,
	protocol.RelayTaskCommand: (*Engine).relayTask,
}

// maxQueuedHooks is the most hook reports that wait for the engine, so an engine that hangs cannot grow the queue without end.
const maxQueuedHooks = 1000

// queuedHooks holds the code of each hook command that answers before the engine applies it.
// Reading handlers in applyHooks is an initialization cycle to Go, because some handlers start background work that calls lock.
var queuedHooks = map[string]handler{
	"hook busy":       (*Engine).hookBusy,
	"hook tool-done":  (*Engine).hookToolDone,
	"hook working":    (*Engine).hookWorking,
	"hook took":       (*Engine).hookTook,
	"hook turn-ended": (*Engine).hookTurnEnded,
	"hook idle":       (*Engine).hookIdle,
	"hook permission": (*Engine).hookPermission,
}

// Handle runs one command and returns its answer. A queued hook report answers without the lock and takes effect later.
// A send to another factory leaves the lock before it calls that factory's sfy process.
func (e *Engine) Handle(req protocol.Request) protocol.Answer {
	if _, queued := queuedHooks[req.Command]; queued {
		return e.queueHook(req)
	}
	ans, out := e.handleLocked(req)
	if out != nil {
		return relayOut(*out)
	}
	return ans
}

// handleLocked runs handle under the lock. The deferred unlock frees the lock also when a command panics.
func (e *Engine) handleLocked(req protocol.Request) (protocol.Answer, *outgoing) {
	e.lock()
	defer e.mu.Unlock()
	return e.handle(req)
}

// handle runs one command under the lock and logs its answer. It returns an outgoing message instead of an answer for a send to another factory.
func (e *Engine) handle(req protocol.Request) (protocol.Answer, *outgoing) {
	ans, out := e.dispatch(req)
	ans.JSON = ans.OK && req.JSON
	if out == nil {
		e.logAnswer(req, ans)
	}
	return ans, out
}

// logClip is the most runes of a report text or an error that one log line holds.
const logClip = 200

// logAnswer writes one line for a refused command and for an accepted report or verdict. The line holds the name that the request claims.
func (e *Engine) logAnswer(req protocol.Request, ans protocol.Answer) {
	taskID := cmp.Or(req.Caller.Task, "-")
	switch {
	case !ans.OK:
		e.logf("refused %q from %s on task %s: %q", req.Command, callerName(req.Caller), taskID, clip(ans.Error))
	case strings.HasPrefix(req.Command, "report ") || strings.HasPrefix(req.Command, "verdict "):
		e.logf("accepted %q from %s on task %s: %q", req.Command, callerName(req.Caller), taskID, clip(text(req, req.Args)))
	}
}

// callerName names the caller of a request for the log. It never reads the token.
func callerName(c protocol.Caller) string {
	name := cmp.Or(c.Agent, "operator")
	if c.Factory != "" {
		name += " of factory " + c.Factory
	}
	return name
}

// clip cuts s to logClip runes and marks a cut with "...".
func clip(s string) string {
	r := []rune(s)
	if len(r) <= logClip {
		return s
	}
	return string(r[:logClip]) + "..."
}

// dispatch runs one command under the lock. It returns an outgoing message instead of an answer for a send to another factory.
func (e *Engine) dispatch(req protocol.Request) (protocol.Answer, *outgoing) {
	cmd, ok := protocol.Lookup(req.Command)
	if !ok {
		return protocol.Answer{Error: fmt.Sprintf("unknown command %q", req.Command)}, nil
	}
	if cmd.Kinds == nil {
		// The command checks its caller itself, against the factory that the caller names.
		text, err := handlers[cmd.Name](e, req)
		if err != nil {
			return protocol.Answer{Error: err.Error()}, nil
		}
		return protocol.Answer{OK: true, Text: text}, nil
	}
	return e.handleLocal(req, cmd)
}

// checkCaller refuses a caller that may not run cmd.
// It returns the request with the agent name that the caller proves.
func (e *Engine) checkCaller(req protocol.Request, cmd protocol.Command) (protocol.Request, error) {
	if req.Caller.Factory != "" {
		return req, fmt.Errorf("%q takes no caller from another factory", req.Command)
	}
	req, err := e.authenticate(req)
	if err != nil {
		return req, err
	}
	req.Caller.Agent = protocol.AgentName(req.Caller.Agent)
	k, known := e.kindOf(req.Caller.Agent)
	if !known {
		return req, fmt.Errorf("unknown caller %q. Agent names are lead, worker-<id> and review-<id>-<round>", req.Caller.Agent)
	}
	if !slices.Contains(cmd.Kinds, protocol.Kind(k)) {
		return req, fmt.Errorf("%q is not for %s. You may run: %s", req.Command, k.label(), allowedBy(k))
	}
	return req, nil
}

// handleLocal runs a command of a caller of this factory. A send to another factory passes the same checks first.
func (e *Engine) handleLocal(req protocol.Request, cmd protocol.Command) (protocol.Answer, *outgoing) {
	req, err := e.checkCaller(req, cmd)
	if err != nil {
		return protocol.Answer{Error: err.Error()}, nil
	}
	if factory, agent, ok := relayTarget(req); ok {
		out, err := e.prepareRelay(req, factory, agent)
		if err != nil {
			return protocol.Answer{Error: err.Error()}, nil
		}
		return protocol.Answer{}, out
	}
	req, warning := oldTarget(req)
	text, err := handlers[cmd.Name](e, req)
	var applied *appliedError
	if errors.As(err, &applied) {
		warning = "sfy: " + strings.ReplaceAll(applied.Error(), "\n", ". ")
	} else if err != nil {
		var retry *retryError
		return protocol.Answer{Error: err.Error(), Warning: warning, Retry: errors.As(err, &retry)}, nil
	}
	e.noteCommand(req)
	return protocol.Answer{OK: true, Text: text, Warning: warning}, nil
}

// oldTarget reads the old name of the lead as the target of send, and returns the warning for it.
func oldTarget(req protocol.Request) (protocol.Request, string) {
	if req.Command != "send" || len(req.Args) == 0 || req.Args[0] != protocol.OldLead {
		return req, ""
	}
	req.Args = append([]string{protocol.Lead}, req.Args[1:]...)
	return req, protocol.OldLeadWarning
}

// allowedBy lists the commands that a kind may run, sorted.
func allowedBy(k kind) string {
	var names []string
	for _, c := range protocol.Commands {
		// The hook commands, restarted and starting are internal, so no error names them.
		if slices.Contains(c.Kinds, protocol.Kind(k)) && !strings.HasPrefix(c.Name, "hook ") && c.Name != "restarted" && c.Name != "starting" {
			names = append(names, c.Name)
		}
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// noteCommand records what a successful command means for the caller's session, and for an agent that the lead answers.
// Only a worker or a reviewer has a report to track. A failed save of a cleared block only goes to the log, since the command itself succeeded.
func (e *Engine) noteCommand(req protocol.Request) {
	if strings.HasPrefix(req.Command, "report ") {
		s := e.sess.agent(req.Caller.Agent)
		s.reported, s.reminders, s.waitNoted = true, 0, false
	}
	id, agent, answer := e.answered(req)
	if err := e.clearBlock(id, agent, answer); err != nil {
		e.logf("block of task %s not cleared: %v", id, err)
	}
}

// answered returns the task and the agent whose blocked report a successful command ends. Both are empty for a command that ends none.
// answer is true when the lead or the operator answered the agent, and false when the agent reported again by itself.
// A successful send or task feedback always has its first argument.
func (e *Engine) answered(req protocol.Request) (id, agent string, answer bool) {
	switch {
	case req.Command == "send" && req.Caller.Agent == protocol.Lead:
		session, _ := e.sess.proc.ParseSession(req.Args[0])
		return session.Task, req.Args[0], true
	case req.Command == "task feedback":
		t, _ := e.st.Task(req.Args[0])
		return t.ID, t.Blocked.Agent, true
	case req.Command != "report blocked" && (strings.HasPrefix(req.Command, "report ") || strings.HasPrefix(req.Command, "verdict ")):
		return req.Caller.Task, req.Caller.Agent, false
	}
	return "", "", false
}

// clearBlock forgets the blocked report of agent on task id. A block of another agent stays, and an empty id or agent clears nothing.
// It loads the task again, so it keeps the change of the command that answered the agent.
// An answer to a blocked worker needs a slot, so answerWorker handles it.
func (e *Engine) clearBlock(id, agent string, answer bool) error {
	if id == "" || agent == "" {
		return nil
	}
	t, err := e.st.Task(id)
	if err != nil || t.Blocked.Agent != agent {
		return err
	}
	// A worker that reports again already runs, so it takes its slot back with no admit.
	freed := answer && t.Blocked.Worker
	t.Blocked = task.Block{}
	if !freed || !t.HoldsSlot() {
		return e.saveUnstamped(t)
	}
	return e.answerWorker(t, agent)
}

// answerWorker gives a slot to a task whose blocked worker got an answer, saves the task, and tells the worker of the answer.
// Without a free slot the task records a slot wait, and the answer stays unread until the tick grants the slot.
func (e *Engine) answerWorker(t task.Task, worker string) error {
	admitted, err := e.admit(&t)
	if err != nil {
		return err
	}
	if err := e.saveUnstamped(t); err != nil {
		return err
	}
	if !admitted {
		return nil
	}
	return e.notes.Message(worker, "answer")
}
