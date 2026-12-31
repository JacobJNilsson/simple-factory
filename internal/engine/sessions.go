package engine

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine/hookqueue"
	"github.com/JacobJNilsson/simple-factory/internal/process"
	"github.com/JacobJNilsson/simple-factory/internal/session"
	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// liveness is the answer of one alive check.
type liveness int

const (
	sessionRuns liveness = iota
	sessionGone
	// sessionUnknown means that the check failed. sfy never reads it as gone.
	sessionUnknown
)

// errAliveUnknown marks a failure that follows from an alive check that could not tell whether a session runs.
var errAliveUnknown = errors.New("cannot tell whether the session runs")

// aliveErrTicks is how many ticks in a row an alive check may fail before sfy tells the lead.
const aliveErrTicks = 3

// aliveEvery is how long the answer of an alive check counts for timedProbe.
// It keeps the alive checks few, and a tick still notices a gone session within 30 seconds.
const aliveEvery = 20 * time.Second

// firstReportWithin is how long a started session may send no hook report before sfy tells the lead.
const firstReportWithin = 3 * time.Minute

// probeState is what the alive checks of one session know.
type probeState struct {
	// checkedAt is the time of answer. It is zero before the first answer and after a failed check.
	checkedAt time.Time
	// answer is what the latest alive check that did not fail answered.
	answer liveness
	// goneTold is true after sfy told the lead that the session no longer runs.
	goneTold bool
	// errs counts the alive checks in a row that failed. A check that answers resets it.
	errs int
	// lastErr is the error of the latest failed alive check.
	lastErr error
	// errTold is true after sfy told the lead that it cannot tell whether the session runs.
	errTold bool
}

// agentState tracks the report rule and the liveness of a session. The delivery module holds the note state.
type agentState struct {
	// reported is true when the agent ran report or verdict in its current turn.
	reported bool
	// reminders counts the turns in a row that ended without a report.
	reminders int
	// waitNoted is true when the worker got the wait note since its last report, so the review it waits for gives no second one.
	waitNoted bool
	// probe holds what the alive checks know.
	probe probeState
	// unresumed is true after a wake of the session failed. A new start or a check that finds it running clears it.
	unresumed bool
	// awaitsFirstReportSince is when sfy started the session. It is zero after a first report or the note about none.
	awaitsFirstReportSince time.Time
}

// sessionEvent is what a counted alive check tells that the lead has not heard yet.
type sessionEvent int

const (
	nothingNew sessionEvent = iota
	becameGone
	cannotTell
	noFirstReport
)

// sessions starts, stops and checks agent sessions, and only it and the engine's lead wake call the launcher for that.
// It keeps what sfy knows of each session in memory without a lock, because the engine serializes every call except the lead wake's start.
type sessions struct {
	l           Launcher
	cfg         config.Config
	proc        process.Process
	taskFile    func(id string) (string, error)
	sharedDir   func(id string) (string, error)
	sharedFiles func(id string) ([]store.SharedFile, error)
	branchOf    func(task.Task) string
	// repoFolder returns the folder of a task's repo, which sfy trusts for the task's sessions.
	repoFolder func(repo string) string
	// gitWritePaths returns the git folders that a commit in the task's worktree writes.
	gitWritePaths func(task.Task) ([]string, error)
	logf          func(format string, args ...any)
	// hooks holds the hook reports that wait for the engine.
	hooks *hookqueue.Queue
	// now is the engine's clock.
	now func() time.Time
	// st keeps the starts that a pause parks, and paused reports whether a pause applies.
	st     store.Store
	paused func() bool
	// forgetNotes drops the delivery state of a session.
	forgetNotes func(name string)
	// endNotes drops the stored texts of a session that ended.
	endNotes func(name string)
	// startingNotes records that a session starts anew.
	startingNotes func(name string)
	// dropEnvToken removes the env token of a session that ended, so old tokens do not stay on disk.
	dropEnvToken func(name string)
	// dropTempDir removes the temporary folder of a session that ended.
	dropTempDir func(name string)
	agents      map[string]*agentState
	// ended holds the tasks whose sessions all ended while the task is approved. It lives in memory only.
	ended map[string]bool
	// gone holds the sessions that a stop or an alive check found gone since they last ran. It lives in memory only.
	gone map[string]bool
}

func (s *sessions) agent(name string) *agentState {
	if s.agents[name] == nil {
		s.agents[name] = &agentState{}
	}
	return s.agents[name]
}

// forget drops what sfy knows of a session that ended or starts again, and its delivery state.
// It also drops the session's waiting hook reports below the mark before, because an earlier session of this name sent them.
func (s *sessions) forget(name string, before uint64) {
	delete(s.agents, name)
	s.forgetNotes(name)
	if n := s.hooks.Cut(name, before); n > 0 {
		s.logf("dropped %d hook reports of %s from before its start or stop", n, name)
	}
}

// alive runs one alive check, stores its answer and records whether the session is gone. The error is set only for sessionUnknown.
// A failed check drops the stored answer, so the next tick checks again.
func (s *sessions) alive(name string) (liveness, error) {
	st := &s.agent(name).probe
	alive, err := s.l.Alive(name)
	if err != nil {
		st.checkedAt = time.Time{}
		return sessionUnknown, err
	}
	// timedProbe gives this answer in place of a check, so it ends a run of failed checks.
	st.errs, st.lastErr, st.errTold = 0, nil, false
	st.answer, st.checkedAt = sessionRuns, s.now()
	if alive {
		s.agent(name).unresumed = false
		delete(s.gone, name)
	} else {
		st.answer = sessionGone
		s.gone[name] = true
	}
	return st.answer, nil
}

// dropAnswer drops the stored answer of a session, so the next tick checks it again.
func (s *sessions) dropAnswer(name string) { s.agent(name).probe.checkedAt = time.Time{} }

// isGone reports whether the check answered gone. A check that failed is never gone.
func (s *sessions) isGone(name string) bool {
	l, _ := s.alive(name)
	return l == sessionGone
}

// probe runs the alive check of a session and counts its failures. It logs the first failure of a run.
func (s *sessions) probe(name string) liveness {
	l, err := s.alive(name)
	if l != sessionUnknown {
		return l
	}
	st := &s.agent(name).probe
	st.errs++
	st.lastErr = err
	if st.errs == 1 {
		s.logf("alive check of %s failed: %v", name, err)
	}
	return l
}

// timedProbe returns the stored answer of a session while it is younger than aliveEvery. Otherwise it probes the session.
// The tick uses it, because a tick runs far more often than a session ends.
func (s *sessions) timedProbe(name string) liveness {
	st := &s.agent(name).probe
	if s.now().Sub(st.checkedAt) < aliveEvery {
		return st.answer
	}
	return s.probe(name)
}

// probeGone is timedProbe for a caller that needs to know only whether the session is gone.
func (s *sessions) probeGone(name string) bool { return s.timedProbe(name) == sessionGone }

// reportArrived ends the wait for the first report of a session.
func (s *sessions) reportArrived(name string) { s.agent(name).awaitsFirstReportSince = time.Time{} }

// watch runs timedProbe on a session, returns its answer, and reports a change that the lead has not heard of.
// A session that is gone is told once, until it runs again. A failed check is told once after aliveErrTicks in a row, and then err holds its error.
// A running session without a first report is told once for each start, after firstReportWithin.
func (s *sessions) watch(name string) (l liveness, ev sessionEvent, err error) {
	l = s.timedProbe(name)
	st := &s.agent(name).probe
	switch l {
	case sessionUnknown:
		if st.errs >= aliveErrTicks && !st.errTold {
			st.errTold = true
			return l, cannotTell, st.lastErr
		}
	case sessionRuns:
		st.goneTold = false
		a := s.agent(name)
		if since := a.awaitsFirstReportSince; !since.IsZero() && s.now().Sub(since) >= firstReportWithin {
			a.awaitsFirstReportSince = time.Time{}
			return l, noFirstReport, nil
		}
	case sessionGone:
		if !st.goneTold {
			st.goneTold = true
			return l, becameGone, nil
		}
	}
	return l, nothingNew, nil
}

// startErrors is a Launcher that can tell why the program of a session did not run.
type startErrors interface{ StartError(name string) string }

// startError returns why the program of the session did not run, as a sentence that follows a note, or "".
func (s *sessions) startError(name string) string {
	l, ok := s.l.(startErrors)
	if !ok {
		return ""
	}
	why := l.StartError(name)
	if why == "" {
		return ""
	}
	return " It could not start: " + why + "."
}

// startList returns the name of the list that a task starts in: its List section, or the start list of the process.
func (s *sessions) startList(t task.Task) string { return cmp.Or(t.List, s.proc.Start) }

// nameOf returns the session name of a claude agent for a task.
// A task session is <prefix>-<id>, and a round session is <prefix>-<id>-<round>. An agent with like has the session of the agent it copies.
func (s *sessions) nameOf(t task.Task, agent string) string {
	o := s.proc.Owner(agent)
	if o.Session == process.SessionRound {
		return roundSession(o.SessionName, t.ID, t.Round)
	}
	return o.SessionName + "-" + t.ID
}

// sessionAgent returns the claude agent at the task's position whose kind matches, else the nearest such agent before it in its list,
// else the first such agent of the task's start list. verdict picks the agents that end at a verdict, and otherwise the agents that end at done or pushed.
func (s *sessions) sessionAgent(t task.Task, verdict bool) string {
	matches := func(name string) bool {
		role := s.proc.Agents[name].Role()
		return role.RunsSession() && (role == process.RoleVerdict) == verdict
	}
	at := t.Position()
	if agents, err := s.proc.Flatten(at.List); err == nil {
		for i := slices.Index(agents, at.Agent); i >= 0; i-- {
			if matches(agents[i]) {
				return agents[i]
			}
		}
	}
	agents, _ := s.proc.Flatten(s.startList(t))
	for _, name := range agents {
		if matches(name) {
			return name
		}
	}
	return ""
}

// workerOf returns the session name of the worker of a task: the session of its nearest claude agent that ends at done or pushed.
func (s *sessions) workerOf(t task.Task) string { return s.nameOf(t, s.sessionAgent(t, false)) }

// reviewerOf returns the session name of the reviewer of the task's round: the session of its nearest claude agent that ends at a verdict.
func (s *sessions) reviewerOf(t task.Task) string { return s.nameOf(t, s.sessionAgent(t, true)) }

// isStartAgent reports whether the agent owner runs the first claude agent that ends at done in the task's start list.
// The Model section of a task sets the model of that agent.
func (s *sessions) isStartAgent(t task.Task, owner string) bool {
	agents, _ := s.proc.Flatten(s.startList(t))
	for _, name := range agents {
		if s.proc.Agents[name].Role() == process.RoleWork {
			return s.proc.Owner(name).Name == owner
		}
	}
	return false
}

// specFor returns the spec of the session of a claude agent for a task. An agent with like gets the spec of the agent it copies.
func (s *sessions) specFor(t task.Task, agent, prompt string) session.Spec {
	o := s.proc.Owner(agent)
	perm := o.Permissions
	name := s.nameOf(t, agent)
	parsed, _ := s.proc.ParseSession(name)
	spec := session.Spec{
		Name: name, Kind: string(sessionKind(parsed)), Harness: o.Harness, Task: t.ID, Dir: t.Dir,
		Prompt: prompt, Protected: t.Protected, UnsandboxedCommands: t.UnsandboxedCommands, Agent: o.Name, Role: o.Prompt, RepoRole: o.RepoPrompt,
		ReadOnly: !perm.Edit, Unsandboxed: !perm.Sandbox, AllowWrite: perm.AllowWrite, DenyRead: perm.DenyRead, PassEnv: perm.PassEnv,
		TrustDir: t.Dir, Allow: perm.Allow, ExcludedCommands: perm.ExcludedCommands,
	}
	if t.Repo != "" {
		spec.TrustDir = s.repoFolder(t.Repo)
	}
	if spec.Kind == string(reviewer) {
		spec.Model = t.ReviewerModelOr(cmp.Or(o.Model, s.cfg.ModelOf(o.Name, o.Harness, true)))
		spec.HasRepo = t.Repo != "" && o.RepoPrompt != ""
		return spec
	}
	spec.Model = cmp.Or(o.Model, s.cfg.ModelOf(o.Name, o.Harness, false))
	if s.isStartAgent(t, o.Name) {
		spec.Model = t.WorkerModel(spec.Model)
	}
	spec.HasRepo, spec.Branch = t.Repo != "", s.branchOf(t)
	if pushRefusal(s.proc, t) == nil {
		spec.PushBranch = spec.Branch
	}
	return spec
}

// start starts the session of a claude agent for a task and resets what sfy knows of the session.
// It changes no state when it fails, except that it forgets that the task's sessions ended and that the session was gone.
func (s *sessions) start(t task.Task, agent, prompt string) error {
	if a := s.proc.Agents[agent]; !a.Role().RunsSession() {
		return fmt.Errorf("cannot start a session for the %s agent %s", a.Harness, agent)
	}
	return s.launch(t, s.specFor(t, agent, prompt))
}

// resume continues the recorded conversation of the session of a claude agent for a task, with note as its first message.
// It stops what remains of the session first, because the start template fails on a name that a terminal session still holds.
func (s *sessions) resume(t task.Task, agent, note string) error {
	if a := s.proc.Agents[agent]; !a.Role().RunsSession() {
		return fmt.Errorf("cannot resume a session for the %s agent %s", a.Harness, agent)
	}
	spec := s.specFor(t, agent, note)
	spec.Resume, spec.ResumePrompt = true, note
	// A paused session runs on until its turn ends, so the park comes before the stop.
	if s.paused() {
		return s.park(t, spec)
	}
	if err := s.stop(spec.Name); err != nil {
		return err
	}
	return s.launch(t, spec)
}

// resetLead stops what remains of the lead's session and resets what sfy knows of it, before the engine starts the lead.
// The reset comes before the start, because hook events that arrive during the start belong to the new session.
func (s *sessions) resetLead(name string) error {
	if err := s.stop(name); err != nil {
		return err
	}
	delete(s.gone, name)
	// The mark comes after the stop, because the old session can still report while it stops.
	s.forget(name, s.hooks.Mark())
	s.startingNotes(name)
	return nil
}

// sharedFilesText returns the paragraph of a prompt that names the files that the lead shared.
func sharedFilesText(files []store.SharedFile) string {
	var b strings.Builder
	b.WriteString("The lead shared these files for this task. Read them with the Read tool:")
	for _, f := range files {
		fmt.Fprintf(&b, "\n- %s (%d bytes)", f.Path, f.Size)
	}
	return b.String()
}

// park stores a start that a pause holds back. A resume keeps a parked new start, which has no conversation to continue.
func (s *sessions) park(t task.Task, spec session.Spec) error {
	entries, err := s.st.Parked(t.ID)
	if old, ok := entries[spec.Name]; err != nil || (spec.Resume && ok && !old.Resume && !old.GoOn) {
		return err
	}
	return s.st.Park(t.ID, spec.Name, store.ParkEntry{Agent: spec.Agent, Prompt: spec.Prompt, Resume: spec.Resume, Push: t.Pushing})
}

// launch starts a session from its spec, the task's task file and its shared files, and resets what sfy knows of the session.
// A pause parks it.
func (s *sessions) launch(t task.Task, spec session.Spec) error {
	if s.paused() {
		return s.park(t, spec)
	}
	file, err := s.taskFile(t.ID)
	if err != nil {
		return err
	}
	spec.TaskFile = file
	spec.GitWrite = s.gitWrite(t, spec)
	if spec.SharedDir, err = s.sharedDir(t.ID); err != nil {
		return err
	}
	files, err := s.sharedFiles(t.ID)
	if err != nil {
		return err
	}
	if len(files) > 0 {
		spec.Prompt += "\n\n" + sharedFilesText(files)
	}
	// A start that fails may still leave a session, so the clear comes first.
	delete(s.ended, t.ID)
	delete(s.gone, spec.Name)
	// The mark comes before the start, because a report that arrives during the start is the new session's.
	before := s.hooks.Mark()
	if err := s.l.Start(spec); err != nil {
		return err
	}
	s.forget(spec.Name, before)
	s.agent(spec.Name).awaitsFirstReportSince = s.now()
	s.startingNotes(spec.Name)
	// This start replaces a parked one, which must not run too. The session runs, so a failure only goes to the log.
	if err := s.st.Unpark(t.ID, spec.Name); err != nil {
		s.logf("parked start of %s not removed: %v", spec.Name, err)
	}
	return nil
}

// gitWrite returns the git folders that the session of spec writes, which only the worker of a task with a repo has.
// A worktree that fails the git check gives no folder, and the worker still starts.
func (s *sessions) gitWrite(t task.Task, spec session.Spec) []string {
	if spec.Kind != string(worker) || t.Repo == "" {
		return nil
	}
	paths, err := s.gitWritePaths(t)
	if err != nil {
		s.logf("%s starts with no git folder to write: %v", spec.Name, err)
	}
	return paths
}

// stop ends a session. A failure counts only while the session still runs, because a session may already be gone.
func (s *sessions) stop(name string) error {
	err := s.l.Stop(name)
	if err == nil {
		return nil
	}
	l, aerr := s.alive(name)
	switch l {
	case sessionUnknown:
		return errors.Join(err, fmt.Errorf("%w of %s: %w", errAliveUnknown, name, aerr))
	case sessionGone:
		return nil
	}
	return err
}

// end stops a session and forgets its state when the stop worked. A session that sfy found gone needs no stop.
// An ended session also loses its env token and its temporary folder.
func (s *sessions) end(name string) error {
	if !s.gone[name] {
		if err := s.stop(name); err != nil {
			return err
		}
	}
	if id, ok := s.proc.ParseSession(name); ok {
		if err := s.st.Unpark(id.Task, name); err != nil {
			return err
		}
	}
	// The end comes first, because forget treats the session as one that starts again and logs the notes that it drops.
	s.endNotes(name)
	// The mark comes after the stop, for the same reason as in resetLead.
	s.forget(name, s.hooks.Mark())
	s.dropEnvToken(name)
	s.dropTempDir(name)
	return nil
}

// checkWorkers tells the lead once when a worker or a reviewer session is gone, and again only after it runs again.
// sfy does not start a new session for one that died. The lead decides what to do, and a message may wake the session.
// A task whose waited-on session is gone frees its slot until the session runs again.
func (e *Engine) checkWorkers() error {
	// The lead hears of no gone session during a pause.
	if _, paused := e.paused(); paused {
		return nil
	}
	tasks, err := e.tickTasks()
	if err != nil {
		return err
	}
	var errs []error
	for _, t := range tasks {
		if t.State.Active() && t.Claim.Ref == "" {
			errs = append(errs, e.checkTask(t))
		}
	}
	return errors.Join(errs...)
}

// checkTask watches the worker of an active task, and its reviewer while it waits for a verdict. It then records whether the waited-on session is gone.
func (e *Engine) checkTask(t task.Task) error {
	live := map[string]liveness{}
	var errs []error
	watch := func(name, role string) {
		l, err := e.watchSession(t, name, role)
		live[name] = l
		errs = append(errs, err)
	}
	watch(e.workerOf(t), "worker")
	if e.waitsForVerdict(t) {
		watch(e.reviewerOf(t), "reviewer")
	}
	return errors.Join(append(errs, e.recordGone(t, live))...)
}

// recordGone saves the waited-on session in t.Gone when its alive check answered gone.
// It clears Gone when Gone names another session than the waited-on one, or when that session runs again. A failed check keeps Gone.
// A session that runs again by itself takes its slot back with no admit, because its agent already runs.
func (e *Engine) recordGone(t task.Task, live map[string]liveness) error {
	waited := e.waitedOn(t)
	l, checked := live[waited]
	gone := t.Gone
	switch {
	case checked && l == sessionGone:
		gone = waited
	case t.Gone != waited || (checked && l == sessionRuns):
		gone = ""
	}
	if gone == t.Gone {
		return nil
	}
	t.Gone = gone
	// The push wait note counts from Updated, so the change keeps it.
	return e.saveUnstamped(t)
}

// waitedOn returns the session whose work the task waits for, or "" when it waits for none.
// That is the worker in working and feedback and during a push wait, and the reviewer of the current round while the task waits for its verdict.
func (e *Engine) waitedOn(t task.Task) string {
	switch {
	case t.State == task.Working, t.State == task.Feedback:
		return e.workerOf(t)
	case t.AwaitsPush():
		return e.workerOf(t)
	case e.waitsForVerdict(t):
		return e.reviewerOf(t)
	}
	return ""
}

// waitsForVerdict reports whether a task in review waits for the verdict of a running reviewer session.
// A task that waits for a push, runs a check, or sits at a shell agent has no such session.
func (e *Engine) waitsForVerdict(t task.Task) bool {
	if !t.AwaitsVerdict() {
		return false
	}
	if _, running := e.checking[t.ID]; running {
		return false
	}
	return e.proc.Agents[t.Position().Agent].Role() == process.RoleVerdict
}

// watchSession runs the alive check of a session, tells the lead what is new, and returns the answer of the check. The role is "worker" or "reviewer".
func (e *Engine) watchSession(t task.Task, name, role string) (liveness, error) {
	l, ev, err := e.sess.watch(name)
	switch ev {
	case cannotTell:
		return l, e.message("lead", "sfy", fmt.Sprintf("sfy cannot tell whether %s runs: %v", name, err))
	case becameGone:
		note := fmt.Sprintf("The %s of task %s is gone. Its session no longer runs.", role, t.ID)
		note += e.sess.startError(name)
		if e.wakes(name) {
			note += " sfy wakes it when a message arrives for it."
		}
		return l, e.message("lead", "sfy", note)
	case noFirstReport:
		return l, e.message("lead", "sfy", fmt.Sprintf(
			"The session %s of task %s runs, but it has not begun its first turn. It may stand at a dialog.", name, t.ID))
	}
	return l, nil
}
