package engine_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/arrival"
	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/session"
	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
	"github.com/JacobJNilsson/simple-factory/internal/workspace"
)

type fakeLauncher struct {
	sent []string
	// checked lists the sessions of the alive checks.
	checked  []string
	dead     map[string]bool
	sendErr  error
	aliveErr error
	// aliveErrOf fails the alive check of one session, before aliveErr applies.
	aliveErrOf map[string]error
	startErr   error
	// startPanic makes the next Start panic.
	startPanic bool
	// onStart runs after each start that worked.
	onStart func(session.Spec)
	stopErr error
	// onStop runs inside each stop.
	onStop func(name string)
	// stopCalls counts the calls to Stop.
	stopCalls int
	// sessionDir is the session folder that StartError reads.
	sessionDir string
	started    []session.Spec
	stopped    []string
	notified   []string
	// notifyErr makes Notify fail.
	notifyErr error
	// escaped lists the sessions where Escape pressed the key, and escapeErr makes Escape fail.
	escaped   []string
	escapeErr error
	// refused lists the slash commands that RefusedCommand refuses.
	refused []string
	// unrecorded lists the sessions with no recorded conversation.
	unrecorded map[string]bool
	// unproven lists the sessions without a proof of their latest start.
	unproven map[string]bool
}

func (f *fakeLauncher) Ready(name string) bool { return !f.unproven[name] }

func (f *fakeLauncher) Resumes(s session.Spec) bool { return !f.unrecorded[s.Name] }

// fakeChannel is the provider's channel for notes.
type fakeChannel struct {
	// canDeliver makes Deliver take the text. deliverErr makes it fail. delivered lists the texts that it took.
	canDeliver bool
	deliverErr error
	delivered  []string
	// stuck is what Stuck reports, and drained is what Drain returns once.
	stuck    bool
	drained  string
	drainErr error
	// canTell makes the channel tell that no text arrived yet. Otherwise it cannot tell.
	canTell bool
}

func (f *fakeChannel) Stuck(string) bool   { return f.stuck }
func (f *fakeChannel) Pending(string) bool { return false }

func (f *fakeChannel) CanTell(string) (bool, string) { return f.canTell, "" }

func (f *fakeChannel) Signs(_ string, ids []string) []arrival.Sign {
	signs := make([]arrival.Sign, len(ids))
	for i := range signs {
		if f.canTell {
			signs[i] = arrival.Sign{State: arrival.NotYet}
		}
	}
	return signs
}

func (f *fakeChannel) Drain(string) (string, error) {
	if f.drainErr != nil {
		return "", f.drainErr
	}
	d := f.drained
	f.drained = ""
	return d, nil
}

func (f *fakeChannel) DeliverNote(name, text, id string) (bool, error) {
	return f.Deliver(name, text, id)
}

func (f *fakeChannel) Deliver(name, text, _ string) (bool, error) {
	if f.deliverErr != nil {
		return false, f.deliverErr
	}
	if !f.canDeliver {
		return false, nil
	}
	f.delivered = append(f.delivered, name+": "+text)
	return true, nil
}

func (f *fakeLauncher) Start(s session.Spec) error {
	if f.startPanic {
		f.startPanic = false
		panic("no pane library")
	}
	if f.startErr != nil {
		return f.startErr
	}
	f.started = append(f.started, s)
	if f.onStart != nil {
		f.onStart(s)
	}
	return nil
}
func (f *fakeLauncher) Send(name, text string) error {
	if f.sendErr != nil {
		return f.sendErr
	}
	f.sent = append(f.sent, name+": "+text)
	return nil
}
func (f *fakeLauncher) Alive(name string) (bool, error) {
	f.checked = append(f.checked, name)
	if err := f.aliveErrOf[name]; err != nil {
		return false, err
	}
	if f.aliveErr != nil {
		return false, f.aliveErr
	}
	return !f.dead[name], nil
}
func (f *fakeLauncher) Stop(name string) error {
	f.stopCalls++
	if f.onStop != nil {
		f.onStop(name)
	}
	if f.stopErr != nil {
		return f.stopErr
	}
	f.stopped = append(f.stopped, name)
	return nil
}
func (f *fakeLauncher) Notify(name, text string) error {
	if f.notifyErr != nil {
		return f.notifyErr
	}
	f.notified = append(f.notified, name+": "+text)
	return nil
}

func (f *fakeLauncher) Escape(name string) error {
	if f.escapeErr != nil {
		return f.escapeErr
	}
	f.escaped = append(f.escaped, name)
	return nil
}

func (f *fakeLauncher) RefusedCommand(name string) bool { return slices.Contains(f.refused, name) }

type fakeWorkspaces struct {
	removed     []string
	restored    []string
	removeErr   error
	dirty       map[string]bool
	beforeCheck func()
	// beforePrepare runs at the start of each Prepare.
	beforePrepare func()
	createErr     error
	// localOnly makes HasRemote report a repo with no remote.
	localOnly bool
	// branchErr fails the branch step of Prepare. branchesMade counts the names it gave out.
	branchErr    error
	branchesMade int
	// integrated lists the tasks that Integrate ran for. integrateErr makes it fail.
	integrated   []string
	integrateErr error
	// remoteErr makes RemoteBranch fail. remoteSHA is the sha it returns, "sha1" when empty.
	remoteErr error
	remoteSHA string
	// confirmErr makes ConfirmRemote fail. confirmSHA is the sha it returns, which is "" for a remote without the branch.
	confirmErr error
	confirmSHA string
	// fetched lists the sha that each FetchBranch got. fetchErr makes it fail.
	fetched  []string
	fetchErr error
	// pushedErr makes AdvanceBranch fail.
	pushedErr error
	// origin is the push URL that Prepare records at the first start of a task with a repo. It is "" for a repo without origin.
	origin string
	// gitFolder is the git folder that GitFolder returns. gitFolderErr makes it fail.
	gitFolder    string
	gitFolderErr error
	// gitWrite is the list that GitWritePaths returns. gitWriteErr makes it fail.
	gitWrite    []string
	gitWriteErr error
}

func (f *fakeWorkspaces) RemoteBranch(task.Task) (string, error) {
	if f.remoteErr != nil {
		return "", f.remoteErr
	}
	if f.remoteSHA != "" {
		return f.remoteSHA, nil
	}
	return "sha1", nil
}

func (f *fakeWorkspaces) ConfirmRemote(task.Task, string) (string, error) {
	return f.confirmSHA, f.confirmErr
}

func (f *fakeWorkspaces) HasRemote(task.Task) (bool, error) { return !f.localOnly, nil }

// Prepare copies a simple version of the real rules, so that tests can seed a legacy task.
func (f *fakeWorkspaces) Prepare(t task.Task) (task.Prepared, error) {
	if f.beforePrepare != nil {
		f.beforePrepare()
	}
	p := task.Prepared{Dir: t.Dir, Branch: t.Branch, Lease: t.Lease, PushURL: t.PushURL}
	if t.Repo != "" {
		if err := f.chooseBranch(t, &p); err != nil {
			return p, fmt.Errorf("choose branch: %w", err)
		}
	}
	if p.Dir != "" {
		return p, nil
	}
	if t.Repo != "" && p.PushURL == "" && !t.Reopened {
		p.PushURL = f.origin
	}
	if t.Reopened {
		f.restored = append(f.restored, t.ID)
	}
	if f.createErr != nil {
		return p, fmt.Errorf("create workspace: %w", f.createErr)
	}
	p.Dir = "/work/" + t.ID
	return p, nil
}

// Reserve is Prepare without the folder.
func (f *fakeWorkspaces) Reserve(t task.Task) (task.Prepared, error) {
	p, err := f.Prepare(t)
	p.Dir = ""
	return p, err
}

func (f *fakeWorkspaces) FetchBranch(_ task.Task, sha, _ string) error {
	f.fetched = append(f.fetched, sha)
	return f.fetchErr
}

func (f *fakeWorkspaces) AdvanceBranch(task.Task, string) error { return f.pushedErr }

// chooseBranch fixes the branch and lease of a task with a repo in p, as the real Prepare does.
func (f *fakeWorkspaces) chooseBranch(t task.Task, p *task.Prepared) error {
	switch {
	case t.Existing != "":
		p.Branch = t.Existing
		if p.Lease == "" {
			sha, err := f.RemoteBranch(t)
			p.Lease = sha
			return err
		}
	case f.BranchOf(t) != "":
		p.Branch = f.BranchOf(t)
	case f.branchErr != nil:
		return f.branchErr
	default:
		f.branchesMade++
		p.Branch = "feat/" + strings.ToLower(t.ID) + "-title"
	}
	return nil
}

func (f *fakeWorkspaces) BranchOf(t task.Task) string {
	if t.Branch == "" && t.Repo != "" && (t.Dir != "" || t.Reopened) {
		return "sfy/" + t.ID
	}
	return t.Branch
}
func (f *fakeWorkspaces) HoldsWork(t task.Task) (bool, error) {
	if f.beforeCheck != nil {
		f.beforeCheck()
	}
	return f.dirty[t.ID], nil
}
func (f *fakeWorkspaces) RepoFolder(repo string) string { return "/folder/" + repo }
func (f *fakeWorkspaces) GitFolder(task.Task) (string, error) {
	return f.gitFolder, f.gitFolderErr
}
func (f *fakeWorkspaces) GitWritePaths(task.Task) ([]string, error) {
	return f.gitWrite, f.gitWriteErr
}
func (f *fakeWorkspaces) Integrate(t task.Task) error {
	f.integrated = append(f.integrated, t.ID)
	return f.integrateErr
}

func (f *fakeWorkspaces) Remove(t task.Task) error {
	if f.removeErr != nil {
		return f.removeErr
	}
	f.removed = append(f.removed, t.ID)
	return nil
}

type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time { return c.now }

type env struct {
	home  string
	st    store.Store
	l     *fakeLauncher
	ch    *fakeChannel
	ws    *fakeWorkspaces
	clock *fakeClock
	e     *engine.Engine
}

func newEnv(t *testing.T) env {
	t.Helper()
	home := t.TempDir()
	st := store.Files(home)
	l, ch, ws := &fakeLauncher{refused: []string{"/clear", "/exit"}}, &fakeChannel{}, &fakeWorkspaces{}
	cfg := config.Config{ReviewRounds: 3, MaxWorkers: 2, ResendMinutes: 5, NoteFallbackAfter: 4 * time.Second, Models: config.Models{Worker: "work-model", Reviewer: "rev-model"}, QuickList: true}
	clock := &fakeClock{now: time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)}
	e := engine.New(st, l, ch, ws, cfg, clock)
	engine.ApplyHooksInline(e)
	return env{home, st, l, ch, ws, clock, e}
}

const taskFile = "# Title\n\n## Description\n\nDo it.\n\n## Goal\n\nDone.\n"

func (v env) seed(t *testing.T, state task.State, round int) {
	t.Helper()
	tk := task.Task{ID: "t1", Title: "Title", Description: "Do it.", Goal: "Done.", State: state, Round: round, Source: "lead"}
	if state != task.New && state != task.Queued {
		tk.Dir = "/work/t1"
	}
	if err := v.st.Create(tk); err != nil {
		t.Fatal(err)
	}
}

func (v env) run(agent, taskID, command, body string, args ...string) protocol.Answer {
	// A hook command of the lead sets or removes the dialog marker before it sends its report.
	if agent == protocol.Lead && slices.Contains([]string{"hook permission", "hook busy", "hook tool-done", "hook turn-ended", "hook idle"}, command) {
		if err := v.st.SetDialog(agent, command == "hook permission"); err != nil {
			panic(err)
		}
	}
	return v.e.Handle(protocol.Request{Caller: protocol.Caller{Agent: agent, Task: taskID}, Command: command, Args: args, Body: body})
}

func (v env) state(t *testing.T, id string) task.Task {
	t.Helper()
	tk, err := v.st.Task(id)
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

func (v env) status(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(v.home, "status.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (v env) statusShows(t *testing.T, id string, state string) {
	t.Helper()
	for _, line := range strings.Split(v.status(t), "\n") {
		if strings.HasPrefix(line, "| "+id+" |") && strings.Contains(line, "| "+state+" |") {
			return
		}
	}
	t.Fatalf("status.md does not show %s as %s:\n%s", id, state, v.status(t))
}

func mustOK(t *testing.T, a protocol.Answer) {
	t.Helper()
	if !a.OK {
		t.Fatalf("answer failed: %s", a.Error)
	}
}

func mustFail(t *testing.T, a protocol.Answer, mention string) {
	t.Helper()
	if a.OK || !strings.Contains(a.Error, mention) {
		t.Fatalf("want an error that names %q, got %+v", mention, a)
	}
}

func (v env) inbox(t *testing.T, agent string) []store.Message {
	t.Helper()
	m, err := v.st.Unread(agent)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestTaskNewFromTheOperatorStartsNewAndMessagesLead(t *testing.T) {
	v := newEnv(t)

	a := v.run("", "", "task new", taskFile)

	mustOK(t, a)
	tk := v.state(t, a.Text)
	if tk.State != task.New || tk.Source != "operator" {
		t.Fatalf("got %+v", tk)
	}
	msgs := v.inbox(t, "lead")
	if len(msgs) != 1 || !strings.Contains(msgs[0].Body, a.Text) || strings.Contains(msgs[0].Body, taskFileIsData) {
		t.Fatalf("lead inbox: %+v", msgs)
	}
	v.statusShows(t, a.Text, "new")
}

func TestTaskNewWithARepoRepliesOnlyTheIdAndGivesNoTrustWarning(t *testing.T) {
	v := newEnv(t)

	withRepo := v.run("", "", "task new", taskFile+"\n## Repo\n\n/some/repo\n")
	without := v.run("", "", "task new", taskFile)

	mustOK(t, withRepo)
	mustOK(t, without)
	if withRepo.Text != "t1" || without.Text != "t2" || withRepo.Warning != "" {
		t.Errorf("replies %q and %q, warning %q", withRepo.Text, without.Text, withRepo.Warning)
	}
	for _, m := range v.inbox(t, "lead") {
		if strings.Contains(m.Body, "Warning") || strings.Contains(m.Body, "trust") {
			t.Errorf("note to the lead names trust: %q", m.Body)
		}
	}
}

func TestTaskNewFromLeadStartsQueued(t *testing.T) {
	v := newEnv(t)

	a := v.run("lead", "", "task new", taskFile)

	mustOK(t, a)
	tk := v.state(t, a.Text)
	if tk.State != task.Queued || tk.Source != "lead" {
		t.Fatalf("got %+v", tk)
	}
	v.statusShows(t, a.Text, "queued")
}

func TestTaskNewWithoutAGoalFailsAndStoresNothing(t *testing.T) {
	v := newEnv(t)

	a := v.run("lead", "", "task new", "# Title\n\n## Description\n\nDo it.\n")

	mustFail(t, a, "Goal")
	tasks, _ := v.st.Tasks()
	if len(tasks) != 0 {
		t.Fatalf("stored %+v", tasks)
	}
}

func TestTaskNewFromAWorkerFailsAndNamesReport(t *testing.T) {
	v := newEnv(t)

	a := v.run("worker-t1", "t1", "task new", taskFile)

	mustFail(t, a, "report")
}

func TestTaskEditReplacesTheGoalOfANewTask(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.New, 0)

	a := v.run("lead", "", "task edit", strings.Replace(taskFile, "Done.", "Better.", 1), "t1")

	mustOK(t, a)
	if g := v.state(t, "t1").Goal; g != "Better." {
		t.Fatalf("goal %q", g)
	}
}

func TestTaskEditByTheLeadAddsAnUnsandboxedSectionToANewDropTask(t *testing.T) {
	v := newEnv(t)
	err := v.st.Create(task.Task{ID: "t1", Title: "Title", Description: "Do it.", Goal: "Done.", State: task.New, Source: "drop:alerts"})
	if err != nil {
		t.Fatal(err)
	}

	a := v.run("lead", "", "task edit", taskFile+"\n## Unsandboxed\n\n- make test\n", "t1")

	mustOK(t, a)
	if got := v.state(t, "t1").UnsandboxedCommands; len(got) != 1 || got[0] != "make test" {
		t.Fatalf("unsandboxed commands %q", got)
	}
}

const editedFile = "# Title\n\n## Description\n\nDo it.\n\n## Goal\n\nBetter.\n"

func editGoal(v env, t *testing.T) {
	t.Helper()
	mustOK(t, v.run("lead", "", "task edit", editedFile, "t1"))
}

func TestTaskEditReplacesTheGoalOfAQueuedTask(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Queued, 0)

	editGoal(v, t)

	if g := v.state(t, "t1").Goal; g != "Better." {
		t.Fatalf("goal %q", g)
	}
}

func TestTaskEditOfAWorkingTaskMessagesTheWorker(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 2)

	editGoal(v, t)

	msgs := v.inbox(t, "worker-t1")
	if len(msgs) != 1 || msgs[0].Body != "The task file for t1 changed. Read "+v.taskFile()+" with the Read tool." {
		t.Fatalf("worker inbox: %+v", msgs)
	}
}

func TestTaskEditOfATaskInReviewMessagesTheReviewer(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Review, 1)

	editGoal(v, t)

	want := "The task file for t1 changed. Read " + v.taskFile() + " with the Read tool."
	msgs := v.inbox(t, "review-t1-1")
	if len(msgs) != 1 || msgs[0].Body != want {
		t.Fatalf("reviewer inbox: %+v", msgs)
	}
}

func TestTaskEditKeepsStateAndRound(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 2)

	editGoal(v, t)

	got := v.state(t, "t1")
	if got.State != task.Working || got.Round != 2 {
		t.Fatalf("state %s, round %d", got.State, got.Round)
	}
}

func TestTaskEditOfAQueuedTaskMessagesNobody(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Queued, 0)

	editGoal(v, t)

	if m := v.inbox(t, "worker-t1"); len(m) != 0 {
		t.Fatalf("worker inbox: %+v", m)
	}
}

func TestTaskEditOfAReopenedQueuedTaskMessagesNobody(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Approved, 1)
	v.feedback(t, fix)

	editGoal(v, t)

	if m := v.inbox(t, "worker-t1"); len(m) != 0 {
		t.Fatalf("worker inbox: %+v", m)
	}
}

func TestTaskEditOfAnEscalatedTaskWithAWorkspaceMessagesTheWorker(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Escalated, 0)

	editGoal(v, t)

	if m := v.inbox(t, "worker-t1"); len(m) != 1 {
		t.Fatalf("worker inbox: %+v", m)
	}
}

func TestTaskEditOfAnEscalatedTaskWithoutAWorkspaceMessagesNobody(t *testing.T) {
	v := newEnv(t)
	tk := task.Task{ID: "t1", Title: "Title", Description: "Do it.", Goal: "Done.", State: task.Escalated, Source: "lead"}
	if err := v.st.Create(tk); err != nil {
		t.Fatal(err)
	}

	editGoal(v, t)

	if m := v.inbox(t, "worker-t1"); len(m) != 0 {
		t.Fatalf("worker inbox: %+v", m)
	}
}

// waitingWorker leaves the worker of a working task idle, so the next message types a note into its pane.
func waitingWorker(v env, t *testing.T) {
	t.Helper()
	v.seed(t, task.Working, 0)
	mustOK(t, v.run("worker-t1", "t1", "report progress", "halfway"))
	mustOK(t, v.run("worker-t1", "t1", "hook turn-ended", ""))
}

// sentTo lists what the fake launcher typed into one pane.
func sentTo(v env, name string) []string {
	var out []string
	for _, s := range v.l.sent {
		if strings.HasPrefix(s, name+": ") {
			out = append(out, s)
		}
	}
	return out
}

func TestTaskEditWithADeadWorkerSessionSucceeds(t *testing.T) {
	v := newEnv(t)
	waitingWorker(v, t)
	v.l.dead = map[string]bool{"worker-t1": true}
	v.l.sendErr = errors.New("no such pane")

	editGoal(v, t)

	if m := v.inbox(t, "worker-t1"); len(m) != 1 {
		t.Fatalf("worker inbox: %+v", m)
	}
}

func TestTaskEditFailsWhenTheNoteFailsForALiveWorker(t *testing.T) {
	v := newEnv(t)
	waitingWorker(v, t)
	v.l.sendErr = errors.New("pane refused")

	a := v.run("lead", "", "task edit", editedFile, "t1")

	mustFail(t, a, "pane refused")
}

func TestTaskEditFailsOnADoneTask(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Done, 0)

	a := v.run("lead", "", "task edit", taskFile, "t1")

	if a.OK {
		t.Fatalf("want an error, got %+v", a)
	}
}

func TestTaskEditFailsOnACancelledTask(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Cancelled, 0)

	a := v.run("lead", "", "task edit", taskFile, "t1")

	if a.OK {
		t.Fatalf("want an error, got %+v", a)
	}
}

func TestTaskEditRefusesANewRepoOnceTheWorkspaceExists(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)

	a := v.run("lead", "", "task edit", taskFile+"\n## Repo\n\nother\n", "t1")

	mustFail(t, a, "repo is fixed")
}

func TestTaskEditRefusesNewProtectedPathsOnceTheWorkspaceExists(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)

	a := v.run("lead", "", "task edit", taskFile+"\n## Protected\n\n- a.go\n", "t1")

	mustFail(t, a, "protected paths are fixed")
}

func TestTaskEditRefusesNewUnsandboxedCommandsOnceTheWorkspaceExists(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)

	a := v.run("lead", "", "task edit", taskFile+"\n## Unsandboxed\n\n- make test\n", "t1")

	mustFail(t, a, "unsandboxed commands are fixed")
}

func TestTaskEditAllowsANewRepoBeforeTheWorkspaceExists(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Queued, 0)

	mustOK(t, v.run("lead", "", "task edit", taskFile+"\n## Repo\n\nother\n", "t1"))

	if r := v.state(t, "t1").Repo; r != "other" {
		t.Fatalf("repo %q", r)
	}
}

func TestTaskEditOfATaskInReviewKeepsTheRunningReviewersPrompt(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	mustOK(t, v.run("worker-t1", "t1", "report done", "", "all", "done"))

	editGoal(v, t)

	if p := v.l.started[0].Prompt; !strings.Contains(p, "Done.") || strings.Contains(p, "Better.") {
		t.Fatalf("prompt %q", p)
	}
}

func TestTheRoundAfterAnEditReviewsTheNewFile(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	mustOK(t, v.run("worker-t1", "t1", "report done", "", "all", "done"))
	editGoal(v, t)
	mustOK(t, v.run("review-t1-1", "t1", "verdict fail", "Tests fail."))

	mustOK(t, v.run("worker-t1", "t1", "report done", "", "again"))

	if p := v.l.started[1].Prompt; !strings.Contains(p, "Better.") {
		t.Fatalf("prompt %q", p)
	}
}

func TestTaskQueueMovesANewTaskToQueued(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.New, 0)

	mustOK(t, v.run("lead", "", "task queue", "", "t1"))

	v.statusShows(t, "t1", "queued")
}

func TestTaskCancelStopsSessionsAndRemovesTheWorkspace(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Review, 1)

	mustOK(t, v.run("", "", "task cancel", "", "t1"))

	v.statusShows(t, "t1", "cancelled")
	if !slices.Equal(v.l.stopped, []string{"worker-t1", "review-t1-0", "review-t1-1"}) || !slices.Equal(v.ws.removed, []string{"t1"}) {
		t.Fatalf("stopped %v removed %v", v.l.stopped, v.ws.removed)
	}
}

func TestSendStoresAMessageForTheAgent(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)

	mustOK(t, v.run("lead", "", "send", "", "worker-t1", "use", "Go"))

	msgs := v.inbox(t, "worker-t1")
	if len(msgs) != 1 || msgs[0].Body != "use Go" || msgs[0].From != "lead" {
		t.Fatalf("got %+v", msgs)
	}
}

func TestReportDoneMovesTheTaskToReviewAndStartsAReviewer(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)

	mustOK(t, v.run("worker-t1", "t1", "report done", "", "all", "done"))

	tk := v.state(t, "t1")
	if tk.State != task.Review || tk.Round != 1 {
		t.Fatalf("got %+v", tk)
	}
	if len(v.l.started) != 1 {
		t.Fatalf("started %+v", v.l.started)
	}
	s := v.l.started[0]
	if s.Name != "review-t1-1" || s.Kind != "reviewer" || s.Model != "rev-model" || s.Dir != "/work/t1" || s.Task != "t1" {
		t.Fatalf("spec %+v", s)
	}
	if !strings.Contains(s.Prompt, "Do it.") || !strings.Contains(s.Prompt, "all done") {
		t.Fatalf("prompt %q", s.Prompt)
	}
	v.statusShows(t, "t1", "review")
}

func TestReportDoneFromAnotherWorkersTaskFails(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)

	a := v.run("worker-t2", "t1", "report done", "", "done")

	mustFail(t, a, "own task")
	if v.state(t, "t1").State != task.Working {
		t.Fatal("state changed")
	}
}

func TestReportBlockedMessagesLeadAndKeepsTheState(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)

	mustOK(t, v.run("worker-t1", "t1", "report blocked", "", "which", "db?"))

	msgs := v.inbox(t, "lead")
	if len(msgs) != 1 || !strings.Contains(msgs[0].Body, "t1") || !strings.Contains(msgs[0].Body, "which db?") {
		t.Fatalf("got %+v", msgs)
	}
	if v.state(t, "t1").State != task.Working {
		t.Fatal("state changed")
	}
}

func TestReportProgressRecordsTheText(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)

	mustOK(t, v.run("worker-t1", "t1", "report progress", "", "half", "way"))

	if p := v.state(t, "t1").Progress; p != "half way" {
		t.Fatalf("progress %q", p)
	}
}

// pass records a passing verdict and has the lead complete the task.
func (v env) pass(t *testing.T) {
	t.Helper()
	mustOK(t, v.run("review-t1-1", "t1", "verdict pass", "Good."))
	mustOK(t, v.run("lead", "", "task complete", "", "t1"))
}

func TestVerdictPassMovesToApprovedAndTellsLead(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Review, 1)

	mustOK(t, v.run("review-t1-1", "t1", "verdict pass", "Looks right."))

	v.statusShows(t, "t1", "approved")
	msgs := v.inbox(t, "lead")
	if len(msgs) != 1 || msgs[0].From != "sfy" || !strings.Contains(msgs[0].Body, "task complete t1") || !strings.Contains(msgs[0].Body, "no repo") {
		t.Fatalf("the lead got %+v", msgs)
	}
	if !slices.Equal(v.l.stopped, []string{"worker-t1", "review-t1-0", "review-t1-1"}) || len(v.ws.removed) != 0 {
		t.Fatalf("stopped %v removed %v", v.l.stopped, v.ws.removed)
	}
	if d := v.state(t, "t1").Dir; d != "/work/t1" {
		t.Fatalf("dir %q", d)
	}
	if _, err := os.Stat(filepath.Join(v.home, "tasks", "t1", "verdicts", "1-pass.md")); err != nil {
		t.Fatal(err)
	}
}

func TestVerdictFailBelowTheLimitMovesToFeedbackAndMessagesTheWorker(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Review, 1)

	mustOK(t, v.run("review-t1-1", "t1", "verdict fail", "Tests fail."))

	v.statusShows(t, "t1", "feedback")
	msgs := v.inbox(t, "worker-t1")
	if len(msgs) != 1 || !strings.Contains(msgs[0].Body, "Tests fail.") {
		t.Fatalf("got %+v", msgs)
	}
	if !slices.Equal(v.l.stopped, []string{"review-t1-1"}) {
		t.Fatalf("stopped %v", v.l.stopped)
	}
}

func TestVerdictFailInTheLastRoundEscalatesAndNotifiesLead(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Review, 3)

	mustOK(t, v.run("review-t1-3", "t1", "verdict fail", "Still wrong."))

	v.statusShows(t, "t1", "escalated")
	if len(v.l.notified) != 1 || !strings.HasPrefix(v.l.notified[0], "lead: ") {
		t.Fatalf("notified %v", v.l.notified)
	}
	if len(v.inbox(t, "lead")) != 1 {
		t.Fatal("the lead got no message")
	}
}

func TestEscalateMovesTheTaskAndNotifiesLead(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)

	mustOK(t, v.run("lead", "", "escalate", "", "t1", "need", "a", "decision"))

	v.statusShows(t, "t1", "escalated")
	if len(v.l.notified) != 1 || !strings.Contains(v.l.notified[0], "need a decision") {
		t.Fatalf("notified %v", v.l.notified)
	}
}

func TestStatusAndTaskListShowTheTasks(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Queued, 0)

	s := v.run("", "", "status", "")
	l := v.run("", "", "task list", "")
	sh := v.run("", "", "task show", "", "t1")

	if !strings.Contains(s.Text, "t1") || !strings.Contains(l.Text, "t1") || !strings.Contains(sh.Text, "Do it.") {
		t.Fatalf("%+v %+v %+v", s, l, sh)
	}
}

func TestAnEndDropsTheOpenTexts(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 1)
	err := v.st.SaveText(store.Text{ID: "000001", To: "worker-t1", Kind: "message", State: "given", Sends: 1})
	if err != nil {
		t.Fatalf("SaveText: %s", err)
	}

	mustOK(t, v.run("lead", "", "task cancel", "", "t1"))

	texts, err := v.st.Texts("worker-t1")
	if err != nil {
		t.Fatalf("Texts: %s", err)
	}
	if len(texts) != 0 {
		t.Fatalf("texts %+v", texts)
	}
}

func TestTaskCancelOfATaskWithoutAWorkspaceStopsNothing(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Queued, 0)

	mustOK(t, v.run("lead", "", "task cancel", "", "t1"))

	if len(v.ws.removed) != 0 || len(v.l.stopped) != 0 {
		t.Fatalf("removed %v stopped %v", v.ws.removed, v.l.stopped)
	}
}

func TestACommandOfAnotherKindFailsAndNamesTheCommandsThatKindMayRun(t *testing.T) {
	v := newEnv(t)

	a := v.run("review-t1-1", "t1", "send", "", "lead", "hi")

	mustFail(t, a, "verdict pass")
}

func TestACallerWithAnUnknownNameFailsEveryCommand(t *testing.T) {
	for _, name := range []string{"Lead", "reviewer-t1", "worker-", "review-t1"} {
		v := newEnv(t)

		a := v.run(name, "t1", "status", "")

		mustFail(t, a, name)
	}
}

func TestReportDoneRestoresTheStateWhenTheReviewerDoesNotStart(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	v.l.startErr = errors.New("no pane")

	a := v.run("worker-t1", "t1", "report done", "", "done")

	mustFail(t, a, "no pane")
	if tk := v.state(t, "t1"); tk.State != task.Working || tk.Round != 0 {
		t.Fatalf("got %+v", tk)
	}
	v.statusShows(t, "t1", "working")
}

func TestCompleteMovesAnApprovedTaskToDoneAndCleansUp(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Approved, 1)

	mustOK(t, v.run("lead", "", "task complete", "", "t1"))

	v.statusShows(t, "t1", "done")
	if !slices.Equal(v.l.stopped, []string{"worker-t1", "review-t1-0", "review-t1-1"}) || !slices.Equal(v.ws.removed, []string{"t1"}) {
		t.Fatalf("stopped %v removed %v", v.l.stopped, v.ws.removed)
	}
}

func TestCompleteOfAWorkingTaskFails(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)

	mustFail(t, v.run("lead", "", "task complete", "", "t1"), "needs approved")
	if v.state(t, "t1").State != task.Working {
		t.Fatal("the task changed state")
	}
}

func TestAWorkerMayNotRunComplete(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Approved, 1)

	mustFail(t, v.run("worker-t1", "t1", "task complete", "", "t1"), "task complete")
	if v.state(t, "t1").State != task.Approved {
		t.Fatal("the task changed state")
	}
}

func TestCancelOfAnApprovedTaskWorks(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Approved, 1)

	mustOK(t, v.run("lead", "", "task cancel", "", "t1"))

	v.statusShows(t, "t1", "cancelled")
	if !slices.Equal(v.ws.removed, []string{"t1"}) {
		t.Fatalf("removed %v", v.ws.removed)
	}
}

func TestTaskEditFailsOnAnApprovedTask(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Approved, 1)

	mustFail(t, v.run("lead", "", "task edit", taskFile, "t1"), "approved")
}

func TestCompleteClearsTheWorkspaceOfTheTask(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Review, 1)

	v.pass(t)

	if d := v.state(t, "t1").Dir; d != "" {
		t.Fatalf("dir %q", d)
	}
}

func TestTaskCancelKeepsTheDirWhenTheWorkspaceStaysBehind(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	v.l.stopErr = errors.New("stuck")

	a := v.run("", "", "task cancel", "", "t1")

	mustFail(t, a, "stuck")
	if tk := v.state(t, "t1"); tk.State != task.Cancelled || tk.Dir == "" {
		t.Fatalf("got %+v", tk)
	}
}

func TestEscalatedTaskWithoutAWorkspaceIsCancelledWithoutSessionCalls(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.New, 0)
	mustOK(t, v.run("lead", "", "escalate", "", "t1", "unclear"))

	mustOK(t, v.run("", "", "task cancel", "", "t1"))

	if len(v.ws.removed) != 0 || len(v.l.stopped) != 0 {
		t.Fatalf("removed %v stopped %v", v.ws.removed, v.l.stopped)
	}
}

func TestVerdictFailSavesTheStateEvenWhenTheReviewerWillNotStop(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Review, 1)
	v.l.stopErr = errors.New("stuck")

	mustFail(t, v.run("review-t1-1", "t1", "verdict fail", "Tests fail."), "stuck")

	v.statusShows(t, "t1", "feedback")
}

func TestVerdictWithAnEmptyBodyFails(t *testing.T) {
	for _, cmd := range []string{"verdict pass", "verdict fail"} {
		v := newEnv(t)
		v.seed(t, task.Review, 1)

		a := v.run("review-t1-1", "t1", cmd, "  \n")

		mustFail(t, a, "empty")
		if v.state(t, "t1").State != task.Review {
			t.Fatal("state changed")
		}
	}
}

func TestSendToAnAgentThatIsNotLiveFails(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Queued, 0)

	for _, to := range []string{"worker-t1", "review-t1-1", "nobody", "worker-t9"} {
		mustFail(t, v.run("lead", "", "send", "", to, "hi"), to)
	}
}

func TestSendToTheReviewerOfATaskInReviewWorks(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Review, 1)

	mustOK(t, v.run("lead", "", "send", "", "review-t1-1", "hi"))
}

func TestTaskShowPrintsTheVerdicts(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Review, 1)
	mustOK(t, v.run("review-t1-1", "t1", "verdict fail", "Tests fail."))

	a := v.run("", "", "task show", "", "t1")

	if !strings.Contains(a.Text, "Tests fail.") {
		t.Fatalf("got %q", a.Text)
	}
}

const (
	reminder = "Your turn ended without a report. If you need an answer, run sfy report blocked <question>."
	note     = "New message. Run: sfy inbox"
)

// marked returns the text of a plain note with its mark, whose id is the seqth one that the engine made.
func marked(text string, seq int) string {
	return fmt.Sprintf("%s\n[sfy-id 1794744000000000000-%06d]", text, seq)
}

func TestTurnEndedFromAWorkerThatDidNotReportTypesTheReminder(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)

	mustOK(t, v.run("worker-t1", "t1", "hook turn-ended", ""))

	if !slices.Equal(v.l.sent, []string{marked("worker-t1: "+reminder, 1)}) {
		t.Fatalf("sent %v", v.l.sent)
	}
}

func TestTurnEndedFromAWorkerThatReportedTypesNoReminder(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	mustOK(t, v.run("worker-t1", "t1", "report progress", "", "half"))

	mustOK(t, v.run("worker-t1", "t1", "hook turn-ended", ""))

	if len(v.l.sent) != 0 {
		t.Fatalf("sent %v", v.l.sent)
	}
}

func TestTurnEndedTypesTheNoteForUnreadMessages(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	mustOK(t, v.run("lead", "", "send", "", "worker-t1", "hi"))

	mustOK(t, v.run("worker-t1", "t1", "report progress", "", "half"))
	mustOK(t, v.run("worker-t1", "t1", "hook turn-ended", ""))

	if !slices.Equal(v.l.sent, []string{"worker-t1: " + note}) {
		t.Fatalf("sent %v", v.l.sent)
	}
}

func TestTheReminderStopsAfterTwoAndLeadGetsOneMessage(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)

	for range 4 {
		mustOK(t, v.run("worker-t1", "t1", "hook turn-ended", ""))
	}

	if !slices.Equal(v.l.sent, []string{marked("worker-t1: "+reminder, 1), marked("worker-t1: "+reminder, 2)}) {
		t.Fatalf("sent %v", v.l.sent)
	}
	msgs := v.inbox(t, "lead")
	if len(msgs) != 1 || !strings.Contains(msgs[0].Body, "worker-t1 ended 2 turns without a report.") {
		t.Fatalf("got %+v", msgs)
	}
}

// The log names a drop at a start only for a session that starts again.
func TestAnEndedSessionDropsItsNotesWithoutNamingAStart(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	mustOK(t, v.run("worker-t1", "t1", "hook turn-ended", ""))
	lines := v.logLines()

	mustOK(t, v.run("lead", "", "task cancel", "", "t1"))

	texts, err := v.st.Texts("worker-t1")
	if err != nil || len(texts) != 0 {
		t.Fatalf("texts %+v, %v", texts, err)
	}
	if log := strings.Join(lines(), "\n"); strings.Contains(log, "at its start") {
		t.Fatalf("log %q", log)
	}
}

const waitNote = "The task is in review. Wait for the verdict. Do not run sfy report."

// noReminderTold fails when sfy sent the worker a reminder or told the lead about turns without a report.
func (v env) noReminderTold(t *testing.T) {
	t.Helper()
	if slices.ContainsFunc(v.l.sent, func(sent string) bool { return strings.HasPrefix(sent, "worker-t1: "+reminder) }) {
		t.Errorf("sent %v", v.l.sent)
	}
	for _, m := range v.inbox(t, "lead") {
		if strings.Contains(m.Body, "without a report") {
			t.Errorf("lead got %q", m.Body)
		}
	}
}

func TestAWorkerWokenInReviewGetsOneWaitNoteAndNoReminder(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Feedback, 1)
	mustOK(t, v.run("worker-t1", "t1", "report done", "", "fixed"))
	mustOK(t, v.run("worker-t1", "t1", "hook turn-ended", ""))

	mustOK(t, v.run("lead", "", "send", "", "worker-t1", "hi"))
	for range 3 {
		mustOK(t, v.run("worker-t1", "t1", "hook turn-ended", ""))
	}

	if !slices.Equal(v.l.sent, []string{"worker-t1: " + note, marked("worker-t1: "+waitNote, 2)}) {
		t.Fatalf("sent %v", v.l.sent)
	}
	v.noReminderTold(t)
}

func TestAWorkerInAReviewThatCountsNoRoundGetsOneWaitNote(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Review, 0)

	for range 3 {
		mustOK(t, v.run("worker-t1", "t1", "hook turn-ended", ""))
	}

	if !slices.Equal(v.l.sent, []string{marked("worker-t1: "+waitNote, 1)}) {
		t.Fatalf("sent %v", v.l.sent)
	}
	v.noReminderTold(t)
}

func TestAWorkerOfAReopenedTaskInReviewGetsNoReminder(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Approved, 1)
	v.feedback(t, fix)
	editGoal(v, t)
	v.tick(t)
	mustOK(t, v.run("worker-t1", "t1", "report done", "", "fixed"))
	mustOK(t, v.run("worker-t1", "t1", "hook turn-ended", ""))

	for range 3 {
		mustFail(t, v.run("worker-t1", "t1", "report done", "", "fixed"), "needs working or feedback")
		mustOK(t, v.run("worker-t1", "t1", "hook turn-ended", ""))
	}

	if !slices.Equal(v.l.sent, []string{marked("worker-t1: "+waitNote, 1)}) {
		t.Fatalf("sent %v", v.l.sent)
	}
	v.noReminderTold(t)
}

func TestAReportResetsTheCountOfReminders(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	mustOK(t, v.run("worker-t1", "t1", "hook turn-ended", ""))
	mustOK(t, v.run("worker-t1", "t1", "hook turn-ended", ""))
	mustOK(t, v.run("worker-t1", "t1", "report progress", "", "half"))
	mustOK(t, v.run("worker-t1", "t1", "hook turn-ended", ""))

	mustOK(t, v.run("worker-t1", "t1", "hook turn-ended", ""))

	if len(v.l.sent) != 3 || len(v.inbox(t, "lead")) != 0 {
		t.Fatalf("sent %v", v.l.sent)
	}
}

func TestTurnEndedFromAReviewerAfterItsVerdictTypesNothing(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Review, 1)
	mustOK(t, v.run("review-t1-1", "t1", "verdict fail", "Tests fail."))

	mustOK(t, v.run("review-t1-1", "t1", "hook turn-ended", ""))
	mustOK(t, v.run("review-t1-1", "t1", "hook turn-ended", ""))

	if len(v.l.sent) != 0 {
		t.Fatalf("sent %v", v.l.sent)
	}
}

func TestTheErrorForAForbiddenCommandListsNoHookCommand(t *testing.T) {
	v := newEnv(t)

	a := v.run("worker-t1", "t1", "task new", taskFile)

	if strings.Contains(a.Error, "hook") || strings.Contains(a.Error, "restarted") {
		t.Fatalf("got %q", a.Error)
	}
}

func TestPermissionFromAWorkerWritesNothingToLeadsInboxAndLogsTheCall(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	var log bytes.Buffer
	v.e.SetLog(&log)

	mustOK(t, v.run("worker-t1", "t1", "hook permission", "Tool: Bash. Command: rm -rf build"))

	if msgs := v.inbox(t, "lead"); len(msgs) != 0 {
		t.Fatalf("the lead got %+v", msgs)
	}
	if len(v.l.sent) != 0 {
		t.Fatalf("typed notes %v", v.l.sent)
	}
	for _, want := range []string{"worker-t1", "Bash", "rm -rf build"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("log lacks %q: %q", want, log.String())
		}
	}
}

func TestPermissionHookDeniesAWorkerAndAReviewerWithAReason(t *testing.T) {
	for _, c := range []struct {
		agent string
		state task.State
	}{{"worker-t1", task.Working}, {"review-t1-1", task.Review}} {
		v := newEnv(t)
		v.seed(t, c.state, 1)

		a := v.run(c.agent, "t1", "hook permission", "Tool: Bash. Command: ls")

		mustOK(t, a)
		if strings.HasPrefix(a.Text, "{") || !strings.Contains(a.Text, "sfy report blocked") {
			t.Errorf("%s reply %q", c.agent, a.Text)
		}
		if !strings.Contains(a.Text, "put each variable in double quotes or write the literal path, run cd and rm in separate calls, and use no loop.") {
			t.Errorf("%s reply %q does not name the shell forms", c.agent, a.Text)
		}
	}
}

func TestPermissionDenialNamesALineOfAReportThatStartsWithAHash(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	reply := func(command string) string {
		a := v.e.Handle(protocol.Request{Caller: protocol.Caller{Agent: "worker-t1", Task: "t1"}, Command: "hook permission", ShellCommand: command})
		mustOK(t, a)
		return a.Text
	}
	usual := reply("ls")
	for command, namesTheHash := range map[string]bool{
		"sfy report done 'Fixed it.\n## Merge risk\nLow.'": true,
		"sfy verdict pass 'Good.\n \t# Notes'":             true,
		"sfy report done 'Fixed it.\nMerge risk: low, #2'": false,
		"sfy report done '# Fixed it.'":                    false,
		"sfy inbox\n# read the messages":                   false,
		"cat notes.md\n## Merge risk":                      false,
	} {
		got := reply(command)
		if named := strings.Contains(got, "starts with #"); named != namesTheHash || (!namesTheHash && got != usual) {
			t.Errorf("%q: reply %q", command, got)
		}
	}
}

func TestReviewerReportBlockedTellsLead(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Review, 1)

	mustOK(t, v.run("review-t1-1", "t1", "report blocked", "", "needs", "network"))

	msgs := v.inbox(t, "lead")
	if len(msgs) != 1 || !strings.Contains(msgs[0].Body, "needs network") {
		t.Fatalf("got %+v", msgs)
	}
	if got := v.state(t, "t1").State; got != task.Review {
		t.Fatalf("task state after the report is %s, want review", got)
	}
}

func TestPermissionDenialLeavesTheResendOfAnUnreadNoteRunning(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	mustOK(t, v.run("lead", "", "send", "", "worker-t1", "hello"))
	mustOK(t, v.run("worker-t1", "t1", "hook permission", "Tool: Bash. Command: ls"))
	before := len(v.l.sent)

	v.clock.now = v.clock.now.Add(5 * time.Minute)
	v.tick(t)

	if len(v.l.sent) != before+1 || !strings.HasPrefix(v.l.sent[before], "worker-t1: ") {
		t.Fatalf("sent %v, before %d", v.l.sent, before)
	}
}

func TestPermissionFromAStaleWorkerIsDeniedAndNotLogged(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Cancelled, 0)
	var log bytes.Buffer
	v.e.SetLog(&log)

	a := v.run("worker-t1", "t1", "hook permission", "Tool: Bash. Command: ls")

	mustOK(t, a)
	if !strings.Contains(a.Text, "sfy report blocked") || log.Len() != 0 {
		t.Fatalf("reply %q, log %q", a.Text, log.String())
	}
}

func TestPermissionFromLeadNotifiesTheOperator(t *testing.T) {
	v := newEnv(t)

	a := v.run("lead", "", "hook permission", "Run make?")

	mustOK(t, a)
	if a.Text != "" {
		t.Fatalf("the lead got reply %q", a.Text)
	}

	if len(v.l.notified) != 1 || !strings.Contains(v.l.notified[0], "Run make?") {
		t.Fatalf("notified %v", v.l.notified)
	}
}

func (v env) queue(t *testing.T, n int) {
	t.Helper()
	for range n {
		mustOK(t, v.run("lead", "", "task new", taskFile))
	}
}

func (v env) tick(t *testing.T) {
	t.Helper()
	if err := v.e.Tick(); err != nil {
		t.Fatal(err)
	}
}

func TestTickStartsWorkersUpToMaxWorkersOldestFirst(t *testing.T) {
	v := newEnv(t)
	v.queue(t, 3)

	v.tick(t)

	var names []string
	for _, s := range v.l.started {
		names = append(names, s.Name)
	}
	if !slices.Equal(names, []string{"worker-t1", "worker-t2"}) {
		t.Fatalf("started %v", names)
	}
	v.statusShows(t, "t3", "queued")
}

func TestTickMovesAStartedTaskToWorkingWithTheWorkspaceDir(t *testing.T) {
	v := newEnv(t)
	v.queue(t, 1)

	v.tick(t)

	tk := v.state(t, "t1")
	if tk.State != task.Working || tk.Dir != "/work/t1" {
		t.Fatalf("got %+v", tk)
	}
	s := v.l.started[0]
	if s.Kind != "worker" || s.Dir != "/work/t1" || s.Model != "work-model" || s.Task != "t1" || !strings.Contains(s.Prompt, "Do it.") {
		t.Fatalf("spec %+v", s)
	}
}

func TestTickPutsATaskBackInQueuedWhenTheWorkerDoesNotStart(t *testing.T) {
	v := newEnv(t)
	v.queue(t, 1)
	noPane := errors.New("no pane")
	v.l.startErr = noPane

	err := v.e.Tick()

	if !errors.Is(err, noPane) {
		t.Fatalf("got %v", err)
	}
	if tk := v.state(t, "t1"); tk.State != task.Queued || tk.Dir != "" {
		t.Fatalf("got %+v", tk)
	}
	if !slices.Equal(v.ws.removed, []string{"t1"}) {
		t.Fatalf("removed %v", v.ws.removed)
	}
}

func TestTickPutsATaskBackInQueuedWhenTheWorkspaceFails(t *testing.T) {
	v := newEnv(t)
	v.queue(t, 1)
	v.ws.createErr = errors.New("disk full")

	err := v.e.Tick()

	if err == nil || v.state(t, "t1").State != task.Queued {
		t.Fatalf("got %v, %+v", err, v.state(t, "t1"))
	}
}

func TestTickRetriesRemoveForACancelledTaskAndClearsDir(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	v.ws.removeErr = errors.New("busy")
	mustFail(t, v.run("", "", "task cancel", "", "t1"), "busy")
	v.ws.removeErr = nil

	v.tick(t)

	if !slices.Equal(v.ws.removed, []string{"t1"}) || v.state(t, "t1").Dir != "" {
		t.Fatalf("removed %v, dir %q", v.ws.removed, v.state(t, "t1").Dir)
	}
}

func TestTickTellsLeadOnceWhenAWorkerIsGone(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	v.l.dead = map[string]bool{"worker-t1": true}

	v.tick(t)
	v.tick(t)

	msgs := v.inbox(t, "lead")
	if len(msgs) != 1 || !strings.Contains(msgs[0].Body, "t1") {
		t.Fatalf("got %+v", msgs)
	}
}

func TestTickTellsLeadAgainWhenAWorkerDiesAfterRunningAgain(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	v.l.dead = map[string]bool{"worker-t1": true}
	v.tick(t)
	v.l.dead = nil
	v.after(t, 20*time.Second)
	v.l.dead = map[string]bool{"worker-t1": true}

	v.after(t, 20*time.Second)

	if n := len(v.inbox(t, "lead")); n != 2 {
		t.Fatalf("got %d messages", n)
	}
}

func TestTickKeepsTheDirWhenRemoveFailsAfterAFailedStart(t *testing.T) {
	v := newEnv(t)
	v.queue(t, 1)
	v.l.startErr = errors.New("no pane")
	v.ws.removeErr = errors.New("busy")

	if err := v.e.Tick(); err == nil {
		t.Fatal("want an error")
	}

	if tk := v.state(t, "t1"); tk.State != task.Queued || tk.Dir != "/work/t1" {
		t.Fatalf("got %+v", tk)
	}
}

func TestThreeFailedStartsEscalateTheTask(t *testing.T) {
	v := newEnv(t)
	v.queue(t, 1)
	v.l.startErr = errors.New("no pane")

	for range 3 {
		_ = v.e.Tick()
	}

	v.statusShows(t, "t1", "escalated")
	msgs := v.inbox(t, "lead")
	if len(msgs) != 1 || !strings.Contains(msgs[0].Body, "t1") || !strings.Contains(msgs[0].Body, "no pane") {
		t.Fatalf("got %+v", msgs)
	}
}

func TestAFailedPreflightEscalatesAtOnceWithTheFix(t *testing.T) {
	v := newEnv(t)
	v.queue(t, 1)
	v.l.startErr = &session.PreflightError{Msg: "install it. Run: sudo apt install bubblewrap socat"}

	_ = v.e.Tick()

	v.statusShows(t, "t1", "escalated")
	msgs := v.inbox(t, "lead")
	if len(msgs) != 1 || !strings.Contains(msgs[0].Body, "sudo apt install bubblewrap socat") || !strings.Contains(msgs[0].Body, "sfy task resume t1") {
		t.Fatalf("got %+v", msgs)
	}
	if len(v.l.notified) != 1 || !strings.Contains(v.l.notified[0], "sudo apt install") {
		t.Fatalf("operator not told: %q", v.l.notified)
	}
}

func TestASuccessfulStartResetsTheCountOfFailedStarts(t *testing.T) {
	v := newEnv(t)
	v.queue(t, 1)
	v.l.startErr = errors.New("no pane")
	_ = v.e.Tick()
	_ = v.e.Tick()
	v.l.startErr = nil
	v.tick(t)
	mustOK(t, v.run("", "", "task cancel", "", "t1"))
	v.queue(t, 1)
	v.l.startErr = errors.New("no pane")

	_ = v.e.Tick()
	_ = v.e.Tick()

	v.statusShows(t, "t2", "queued")
}

const protectedTaskFile = taskFile + "\n## Protected\n\n- SPEC.md\n- internal/store\n"

func TestStartedWorkerKnowsWhetherTheTaskHasARepo(t *testing.T) {
	for name, tc := range map[string]struct {
		file     string
		want     bool
		trustDir string
	}{
		"no repo": {taskFile, false, "/work/t1"},
		"repo":    {taskFile + "\n## Repo\n\nhttps://example.com/r.git\n", true, "/folder/https://example.com/r.git"},
	} {
		t.Run(name, func(t *testing.T) {
			v := newEnv(t)
			mustOK(t, v.run("lead", "", "task new", tc.file))

			v.tick(t)

			if len(v.l.started) != 1 || v.l.started[0].HasRepo != tc.want || v.l.started[0].TrustDir != tc.trustDir {
				t.Fatalf("started %+v, want HasRepo %v and TrustDir %s", v.l.started, tc.want, tc.trustDir)
			}
		})
	}
}

func TestStartedSessionsCarryTheTasksProtectedPaths(t *testing.T) {
	v := newEnv(t)
	mustOK(t, v.run("lead", "", "task new", protectedTaskFile))
	want := []string{"SPEC.md", "internal/store"}

	v.tick(t)
	mustOK(t, v.run("worker-t1", "t1", "report done", "", "finished"))

	if len(v.l.started) != 2 {
		t.Fatalf("started %+v", v.l.started)
	}
	for _, s := range v.l.started {
		if !reflect.DeepEqual(s.Protected, want) {
			t.Fatalf("%s protected %v, want %v", s.Name, s.Protected, want)
		}
	}
}

func TestStartedSessionsCarryOnlyTheirOwnTasksUnsandboxedCommands(t *testing.T) {
	v := newEnv(t)
	mustOK(t, v.run("lead", "", "task new", taskFile+"\n## Unsandboxed\n\n- make test\n- docker compose *\n"))
	mustOK(t, v.run("lead", "", "task new", taskFile))
	want := map[string][]string{
		"worker-t1":   {"make test", "docker compose *"},
		"review-t1-1": {"make test", "docker compose *"},
		"worker-t2":   nil,
	}

	v.tick(t)
	mustOK(t, v.run("worker-t1", "t1", "report done", "", "finished"))

	got := map[string][]string{}
	for _, s := range v.l.started {
		got[s.Name] = s.UnsandboxedCommands
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unsandboxed commands %v, want %v", got, want)
	}
}

func TestResumeReturnsAWorkingTaskToWorking(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	mustOK(t, v.run("lead", "", "escalate", "", "t1", "stuck"))

	mustOK(t, v.run("", "", "task resume", "", "t1"))

	if tk := v.state(t, "t1"); tk.State != task.Working || tk.Before != "" {
		t.Fatalf("got %+v", tk)
	}
}

func TestResumeTellsTheWorkerToGoOn(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	mustOK(t, v.run("lead", "", "escalate", "", "t1", "stuck"))

	mustOK(t, v.run("", "", "task resume", "", "t1"))

	msgs := v.inbox(t, "worker-t1")
	if len(msgs) != 1 || msgs[0].Body != "Task t1 is resumed. Go on, and report as usual." {
		t.Fatalf("worker got %+v", msgs)
	}
}

func TestResumeKeepsTheRoundOfAFeedbackTask(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Feedback, 2)
	mustOK(t, v.run("lead", "", "escalate", "", "t1", "stuck"))

	mustOK(t, v.run("lead", "", "task resume", "", "t1"))

	if tk := v.state(t, "t1"); tk.State != task.Feedback || tk.Round != 2 {
		t.Fatalf("got %+v", tk)
	}
}

// failLastRound escalates task t1 through a failed verdict in the last review round.
func (v env) failLastRound(t *testing.T) {
	t.Helper()
	v.seed(t, task.Review, 3)
	mustOK(t, v.run("review-t1-3", "t1", "verdict fail", "Still wrong."))
}

func TestTheLastFailedRoundSendsTheWorkerTheVerdict(t *testing.T) {
	v := newEnv(t)
	v.failLastRound(t)

	msgs := v.inbox(t, "worker-t1")

	if len(msgs) != 1 || !strings.Contains(msgs[0].Body, "Review round 3 of task t1 failed") || !strings.Contains(msgs[0].Body, "Still wrong.") {
		t.Fatalf("worker got %+v", msgs)
	}
}

func TestResumeAfterTheLastFailedRoundGoesToFeedbackWithTheSameRound(t *testing.T) {
	v := newEnv(t)
	v.failLastRound(t)

	mustOK(t, v.run("lead", "", "task resume", "", "t1"))

	if tk := v.state(t, "t1"); tk.State != task.Feedback || tk.Round != 3 {
		t.Fatalf("got %+v", tk)
	}
}

func TestReportDoneAfterThatResumeStartsTheNextRound(t *testing.T) {
	v := newEnv(t)
	v.failLastRound(t)
	mustOK(t, v.run("lead", "", "task resume", "", "t1"))

	mustOK(t, v.run("worker-t1", "t1", "report done", "", "fixed"))

	if tk := v.state(t, "t1"); tk.State != task.Review || tk.Round != 4 {
		t.Fatalf("got %+v", tk)
	}
}

func TestResumeOfAQueuedEscalationGoesBackToQueuedWithoutAWorkerMessage(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Queued, 0)
	mustOK(t, v.run("lead", "", "escalate", "", "t1", "unclear"))

	mustOK(t, v.run("lead", "", "task resume", "", "t1"))

	v.statusShows(t, "t1", "queued")
	if len(v.inbox(t, "worker-t1")) != 0 {
		t.Fatal("a worker that does not run got a message")
	}
}

func TestResumeFailsForATaskThatIsNotEscalated(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)

	ans := v.run("lead", "", "task resume", "", "t1")

	if ans.OK || !strings.Contains(ans.Error, "needs escalated") {
		t.Fatalf("got %+v", ans)
	}
	if v.state(t, "t1").State != task.Working {
		t.Fatal("the task changed state")
	}
}

func TestPassKeepsAWorkspaceThatHoldsWork(t *testing.T) {
	v := newEnv(t)
	v.ws.dirty = map[string]bool{"t1": true}
	v.seed(t, task.Review, 1)

	v.pass(t)

	if len(v.ws.removed) != 0 {
		t.Fatalf("removed %v", v.ws.removed)
	}
}

func TestPassTellsLeadThatTheWorkspaceHoldsWork(t *testing.T) {
	v := newEnv(t)
	v.ws.dirty = map[string]bool{"t1": true}
	v.seed(t, task.Review, 1)

	v.pass(t)

	want := "Task t1 is done, but its workspace /work/t1 still holds work, so sfy kept it."
	var found bool
	for _, m := range v.inbox(t, "lead") {
		found = found || m.Body == want
	}
	if !found {
		t.Fatalf("the lead got no %q", want)
	}
}

func TestCancelKeepsAWorkspaceThatHoldsWork(t *testing.T) {
	v := newEnv(t)
	v.ws.dirty = map[string]bool{"t1": true}
	v.seed(t, task.Working, 0)

	mustOK(t, v.run("", "", "task cancel", "", "t1"))

	if len(v.ws.removed) != 0 {
		t.Fatalf("removed %v", v.ws.removed)
	}
}

func TestCancelTellsLeadThatTheWorkspaceHoldsWork(t *testing.T) {
	v := newEnv(t)
	v.ws.dirty = map[string]bool{"t1": true}
	v.seed(t, task.Working, 0)

	mustOK(t, v.run("", "", "task cancel", "", "t1"))

	msgs := v.inbox(t, "lead")
	if len(msgs) != 1 || msgs[0].Body != "Task t1 is cancelled, but its workspace /work/t1 still holds work, so sfy kept it." {
		t.Fatalf("the lead got %+v", msgs)
	}
}

// withRealWorkspace gives v an engine on a real workspace and a no-repo task t1 in review, and returns its workspace folder.
func withRealWorkspace(t *testing.T, v *env) string {
	t.Helper()
	ws := workspace.New(t.TempDir())
	v.e = engine.New(v.st, v.l, v.ch, ws, config.Config{ReviewRounds: 3, MaxWorkers: 2}, v.clock)
	tk := task.Task{ID: "t1", Title: "Title", Description: "Do it.", Goal: "Done.", State: task.Review, Round: 1, Source: "lead"}
	p, err := ws.Prepare(tk)
	if err != nil {
		t.Fatal(err)
	}
	tk.Dir = p.Dir
	if err := v.st.Create(tk); err != nil {
		t.Fatal(err)
	}
	return p.Dir
}

func TestPassKeepsAPlainFolderThatHoldsAFile(t *testing.T) {
	v := newEnv(t)
	dir := withRealWorkspace(t, &v)
	answer := filepath.Join(dir, "answer.md")
	if err := os.WriteFile(answer, []byte("42"), 0o600); err != nil {
		t.Fatal(err)
	}

	v.pass(t)

	if _, err := os.Stat(answer); err != nil {
		t.Fatalf("the deliverable is gone: %v", err)
	}
}

func TestPassKeepsANoRepoWorkspaceWithAClone(t *testing.T) {
	v := newEnv(t)
	dir := withRealWorkspace(t, &v)
	clone := filepath.Join(dir, "repo", ".git")
	if err := os.MkdirAll(clone, 0o700); err != nil {
		t.Fatal(err)
	}

	v.pass(t)

	if _, err := os.Stat(clone); err != nil {
		t.Fatalf("the clone is gone: %v", err)
	}
	want := "Task t1 is done, but its workspace " + dir + " still holds work, so sfy kept it."
	if notes := leadNotes(t, v); !slices.Contains(notes, want) {
		t.Fatalf("the lead got %q, want %q", notes, want)
	}
}

func TestTickAfterAFailedSaveTellsLeadOnceThatTheWorkspaceWasKept(t *testing.T) {
	v := newEnv(t)
	v.ws.dirty = map[string]bool{"t1": true}
	v.seed(t, task.Review, 1)
	taskDir := filepath.Join(v.home, "tasks", "t1")
	// The save in cleanup fails because its folder cannot take new files.
	v.ws.beforeCheck = func() { _ = os.Chmod(taskDir, 0o500) }

	mustOK(t, v.run("review-t1-1", "t1", "verdict pass", "Good."))
	if ans := v.run("lead", "", "task complete", "", "t1"); ans.OK {
		t.Fatal("the failed save went unreported")
	}
	if err := os.Chmod(taskDir, 0o700); err != nil {
		t.Fatal(err)
	}
	v.ws.beforeCheck = nil
	if err := v.e.Tick(); err != nil {
		t.Fatal(err)
	}

	var kept int
	for _, m := range v.inbox(t, "lead") {
		if strings.Contains(m.Body, "still holds work") {
			kept++
		}
	}
	if kept != 1 {
		t.Fatalf("the lead heard %d times", kept)
	}
}

func TestTickAfterAKeptWorktreeSendsLeadNothing(t *testing.T) {
	v := newEnv(t)
	v.ws.dirty = map[string]bool{"t1": true}
	v.seed(t, task.Review, 1)
	v.pass(t)
	before := len(v.inbox(t, "lead"))

	if err := v.e.Tick(); err != nil {
		t.Fatal(err)
	}

	if after := len(v.inbox(t, "lead")); after != before {
		t.Fatalf("the lead got %d messages before and %d after the tick", before, after)
	}
}

func TestResumeIntoReviewTellsTheReviewerToo(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Review, 1)
	mustOK(t, v.run("lead", "", "escalate", "", "t1", "stuck"))

	mustOK(t, v.run("lead", "", "task resume", "", "t1"))

	want := "Task t1 is resumed. Go on, and report as usual."
	for _, name := range []string{"worker-t1", "review-t1-1"} {
		if msgs := v.inbox(t, name); len(msgs) != 1 || msgs[0].Body != want {
			t.Fatalf("%s got %+v", name, msgs)
		}
	}
}

// escalateWithAWaitingWorker escalates task t1 while its worker waits for input, so a note to it goes to the launcher.
// The report and the turn end are the shortest public way to reach that state.
func (v env) escalateWithAWaitingWorker(t *testing.T) {
	t.Helper()
	v.seed(t, task.Working, 0)
	mustOK(t, v.run("worker-t1", "t1", "report progress", "", "half"))
	mustOK(t, v.run("worker-t1", "t1", "hook turn-ended", ""))
	mustOK(t, v.run("lead", "", "escalate", "", "t1", "stuck"))
	v.l.sendErr = errors.New("no such pane")
}

func TestResumeRefusesAndSuggestsFeedbackWhenTheWorkerSessionIsGone(t *testing.T) {
	v := newEnv(t)
	v.escalateWithAWaitingWorker(t)
	v.l.dead = map[string]bool{"worker-t1": true}

	ans := v.run("lead", "", "task resume", "", "t1")

	if ans.OK || !strings.Contains(ans.Error, "sfy task feedback t1") || !strings.Contains(ans.Error, "sfy task cancel t1") {
		t.Fatalf("got %+v", ans)
	}
	if msgs := v.inbox(t, "worker-t1"); len(msgs) != 0 {
		t.Fatalf("a message was stored for a gone session: %+v", msgs)
	}
}

func TestSendRefusesAndSuggestsFeedbackWhenTheWorkerSessionIsGone(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	v.l.dead = map[string]bool{"worker-t1": true}

	ans := v.run("lead", "", "send", "", "worker-t1", "hello")

	if ans.OK || !strings.Contains(ans.Error, "sfy task feedback t1") {
		t.Fatalf("got %+v", ans)
	}
	if msgs := v.inbox(t, "worker-t1"); len(msgs) != 0 {
		t.Fatalf("a message was stored for a gone session: %+v", msgs)
	}
}

func TestSendToAWorkerWhoseAliveCheckFailsStoresTheMessage(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	v.l.aliveErr = errors.New("exit status 2")

	mustOK(t, v.run("lead", "", "send", "", "worker-t1", "hello"))

	if msgs := v.inbox(t, "worker-t1"); len(msgs) != 1 || msgs[0].Body != "hello" {
		t.Fatalf("worker got %+v", msgs)
	}
}

func TestResumeOfAWorkerWhoseAliveCheckFailsResumesTheTask(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	mustOK(t, v.run("lead", "", "escalate", "", "t1", "stuck"))
	v.l.aliveErr = errors.New("exit status 2")

	mustOK(t, v.run("lead", "", "task resume", "", "t1"))

	if tk := v.state(t, "t1"); tk.State != task.Working {
		t.Fatalf("got %+v", tk)
	}
}

func TestLeadHearsOfAnAliveErrorAfterAFewTicksInARowAndOnlyOnce(t *testing.T) {
	v := newEnv(t)
	var log bytes.Buffer
	v.e.SetLog(&log)
	v.seed(t, task.Working, 0)
	v.l.aliveErr = errors.New("exit status 2")

	for range 6 {
		v.tick(t)
		if len(v.inbox(t, "lead")) != 0 && strings.Contains(v.inbox(t, "lead")[0].Body, "cannot tell") {
			break
		}
	}

	var told []string
	for _, m := range v.inbox(t, "lead") {
		told = append(told, m.Body)
	}
	want := []string{"sfy cannot tell whether worker-t1 runs: exit status 2"}
	if !slices.Equal(want, told) {
		t.Fatalf("messages to the lead %q, want %q", told, want)
	}
	for range 3 {
		v.tick(t)
	}
	if got := len(v.inbox(t, "lead")); got != 1 {
		t.Fatalf("the lead got %d messages after more ticks", got)
	}
	if got := strings.Count(log.String(), "alive check of worker-t1 failed"); got != 1 {
		t.Fatalf("log %q", log.String())
	}
}

func TestLeadHearsNothingWhenTheAliveErrorsAreNotInARow(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	for range 4 {
		v.l.aliveErr = errors.New("exit status 2")
		v.tick(t)
		v.tick(t)
		v.l.aliveErr = nil
		v.tick(t)
	}

	if msgs := v.inbox(t, "lead"); len(msgs) != 0 {
		t.Fatalf("the lead got %+v", msgs)
	}
}

func TestCleanupDoesNotRetryOnEveryTickWhileTheAliveCheckErrors(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Cancelled, 0)
	v.l.stopErr = errors.New("stop failed")
	v.l.aliveErr = errors.New("exit status 2")

	for range 5 {
		_ = v.e.Tick()
	}

	if v.l.stopCalls != 1 {
		t.Fatalf("stop ran %d times in 5 ticks", v.l.stopCalls)
	}
}

func TestResumeFailsWhenTheNoteFailsAndTheSessionRuns(t *testing.T) {
	v := newEnv(t)
	v.escalateWithAWaitingWorker(t)

	ans := v.run("lead", "", "task resume", "", "t1")

	if ans.OK || !strings.Contains(ans.Error, "no such pane") {
		t.Fatalf("got %+v", ans)
	}
}

func TestResumeFailsWhenTheMessageCannotBeStoredAndTheSessionIsGone(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	mustOK(t, v.run("lead", "", "escalate", "", "t1", "stuck"))
	v.l.dead = map[string]bool{"worker-t1": true}
	// A file where the inbox folder belongs makes every write to that inbox fail.
	if err := os.MkdirAll(filepath.Join(v.home, "inbox"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v.home, "inbox", "worker-t1"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if ans := v.run("lead", "", "task resume", "", "t1"); ans.OK {
		t.Fatal("resume reported success although the message was lost")
	}
}

func TestCancelOfAnEscalatedTaskClearsTheStateBefore(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	mustOK(t, v.run("lead", "", "escalate", "", "t1", "stuck"))

	mustOK(t, v.run("lead", "", "task cancel", "", "t1"))

	if tk := v.state(t, "t1"); tk.State != task.Cancelled || tk.Before != "" {
		t.Fatalf("got %+v", tk)
	}
}

func TestLeadEscalatingATaskGetsNoMessageAboutIt(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)

	mustOK(t, v.run("lead", "", "escalate", "", "t1", "need", "a", "decision"))

	if msgs := v.inbox(t, "lead"); len(msgs) != 0 {
		t.Fatalf("got %+v", msgs)
	}
	if len(v.l.notified) != 1 {
		t.Fatalf("notified %v", v.l.notified)
	}
}

func TestARestartedEngineTypesTheNoteForAnIdleLeadAfterResendMinutes(t *testing.T) {
	v := newEnv(t)
	fresh := engine.New(v.st, v.l, v.ch, v.ws, config.Config{ResendMinutes: 5, MaxWorkers: 2}, v.clock)
	answer := fresh.Handle(protocol.Request{Caller: protocol.Caller{}, Command: "task new", Body: taskFile})
	mustOK(t, answer)
	v.clock.now = v.clock.now.Add(5 * time.Minute)

	if err := fresh.Tick(); err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(v.l.sent, []string{"lead: " + note}) {
		t.Fatalf("sent %v", v.l.sent)
	}
}

func TestEngineLogsOnceWhenATickSkipsAnUnreadLeadThatIsNotAlive(t *testing.T) {
	v := newEnv(t)
	var log bytes.Buffer
	v.e.SetLog(&log)
	mustOK(t, v.run("", "", "task new", taskFile))
	v.l.dead = map[string]bool{"lead": true}
	v.clock.now = v.clock.now.Add(5 * time.Minute)

	v.tick(t)
	v.tick(t)

	if lines := strings.Count(log.String(), "\n"); lines != 1 || len(v.l.sent) != 0 {
		t.Fatalf("log %q, sent %v", log.String(), v.l.sent)
	}
}

func TestEngineLogsAgainForASecondPeriodInWhichLeadIsNotAlive(t *testing.T) {
	v := newEnv(t)
	var log bytes.Buffer
	v.e.SetLog(&log)
	mustOK(t, v.run("", "", "task new", taskFile))
	v.clock.now = v.clock.now.Add(time.Minute)
	v.l.dead = map[string]bool{"lead": true}
	v.tick(t)
	v.l.dead = nil
	v.after(t, 20*time.Second)
	v.l.dead = map[string]bool{"lead": true}

	v.after(t, 20*time.Second)

	if lines := strings.Count(log.String(), "\n"); lines != 2 {
		t.Fatalf("log %q", log.String())
	}
}

func TestEngineLogsOnceWhenTheAliveCheckOfLeadFails(t *testing.T) {
	v := newEnv(t)
	var log bytes.Buffer
	v.e.SetLog(&log)
	mustOK(t, v.run("", "", "task new", taskFile))
	v.clock.now = v.clock.now.Add(5 * time.Minute)
	v.l.aliveErr = errors.New("acme failed")

	v.tick(t)
	v.tick(t)

	if got := strings.Count(log.String(), "alive check"); got != 1 || len(v.l.sent) != 1 {
		t.Fatalf("log %q, sent %v", log.String(), v.l.sent)
	}
}

func TestResumeNoteReachesAWorkerWhoseTurnEndedDuringTheEscalation(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	mustOK(t, v.run("lead", "", "escalate", "", "t1", "unclear"))
	mustOK(t, v.run("worker-t1", "t1", "hook turn-ended", ""))
	if len(v.l.sent) != 0 {
		t.Fatalf("an escalated worker got a note: %v", v.l.sent)
	}

	mustOK(t, v.run("lead", "", "task resume", "", "t1"))

	if !slices.Equal(v.l.sent, []string{"worker-t1: " + note}) {
		t.Fatalf("sent %v", v.l.sent)
	}
}

func TestIdleOfAnEscalatedWorkerTypesNothingButRecordsTheWait(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	mustOK(t, v.run("lead", "", "escalate", "", "t1", "unclear"))

	mustOK(t, v.run("worker-t1", "t1", "hook idle", ""))
	if len(v.l.sent) != 0 {
		t.Fatalf("sent %v", v.l.sent)
	}
	mustOK(t, v.run("lead", "", "task resume", "", "t1"))

	if got := sentTo(v, "worker-t1"); !slices.Equal(got, []string{"worker-t1: " + note}) {
		t.Fatalf("sent %v", got)
	}
}

func TestAnApprovedTaskHoldsNoWorkerSlot(t *testing.T) {
	v := newEnv(t)
	v.queue(t, 3)
	tk := v.state(t, "t1")
	tk.State, tk.Dir = task.Approved, "/work/t1"
	if err := v.st.Save(tk); err != nil {
		t.Fatal(err)
	}

	v.tick(t)

	if len(v.l.started) != 2 {
		t.Fatalf("started %d workers", len(v.l.started))
	}
}

func TestTickSendsNoNoticeAndNoResendForAnApprovedTask(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Approved, 1)
	v.l.dead = map[string]bool{"worker-t1": true}
	if err := v.st.Send(store.Message{ID: "1", From: "lead", To: "worker-t1", Body: "hi", Created: v.clock.now}); err != nil {
		t.Fatal(err)
	}

	v.tick(t)
	v.clock.now = v.clock.now.Add(10 * time.Minute)
	v.tick(t)

	if len(v.inbox(t, "lead")) != 0 || len(v.l.sent) != 0 {
		t.Fatalf("the lead got %+v, sent %v", v.inbox(t, "lead"), v.l.sent)
	}
}

func TestTickEndsTheSessionsOfAnApprovedTaskOnTheFirstTick(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Approved, 1)

	v.tick(t)

	if !slices.Equal(v.l.stopped, []string{"worker-t1", "review-t1-0", "review-t1-1"}) {
		t.Fatalf("stopped %v", v.l.stopped)
	}
}

func TestSendToTheWorkerOfAnApprovedTaskFails(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Approved, 1)

	mustFail(t, v.run("lead", "", "send", "hi", "worker-t1"), "does not run")
}
