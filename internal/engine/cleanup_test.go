package engine_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/agentproc"
	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/identity"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// An approved task gets one stop for each of its sessions, however many ticks run.
func TestTickStopsTheSessionsOfAnApprovedTaskOnce(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Approved, 2)

	for range 3 {
		v.tick(t)
	}

	want := []string{"worker-t1", "review-t1-0", "review-t1-1", "review-t1-2"}
	if !slices.Equal(v.l.stopped, want) {
		t.Fatalf("stopped %v", v.l.stopped)
	}
}

// An ended session that an older sfy started with its token in SFY_TOKEN loses its token file. A session with a process record keeps it.
func TestEndingASessionRemovesItsEnvToken(t *testing.T) {
	v := newEnv(t)
	folder := identity.Folder{Home: v.home}
	v.e.SetAuth(folder)
	v.seed(t, task.Approved, 1)
	issue(t, v, "worker-t1")
	issue(t, v, "review-t1-1")
	record := filepath.Join(v.home, "sessions", "review-t1-1", agentproc.ProcessFile)
	if err := os.WriteFile(record, []byte(`{"pid":1,"start":"any"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	v.tick(t)

	if folder.Token("worker-t1") != "" {
		t.Error("the env token of the ended worker stays")
	}
	if folder.Token("review-t1-1") == "" {
		t.Error("the token of a session with a process record is gone")
	}
}

// fakeTempDirs records the sessions whose temporary folder the engine sets aside.
type fakeTempDirs struct {
	// recorded are the sessions that have a folder. Sweep asks about each.
	recorded []string
	setAside []string
	// err fails SetAside.
	err error
	// deletion is what SetAside returns. Without it, the deletion does nothing.
	deletion func() error
	// deleteSetAside is what DeleteSetAside runs. Without it, DeleteSetAside does nothing.
	deleteSetAside func() error
}

func (f *fakeTempDirs) DeleteSetAside() error {
	if f.deleteSetAside == nil {
		return nil
	}
	return f.deleteSetAside()
}

func (f *fakeTempDirs) SetAside(name string) (func() error, error) {
	f.setAside = append(f.setAside, name)
	if f.deletion == nil {
		return func() error { return nil }, f.err
	}
	return f.deletion, f.err
}

func (f *fakeTempDirs) Sweep(keep func(string) bool) error {
	var errs []error
	for _, name := range f.recorded {
		if !keep(name) {
			_, err := f.SetAside(name)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func TestTheEndOfASessionDoesNotWaitForTheDeletionOfItsFolder(t *testing.T) {
	v := newEnv(t)
	release := make(chan struct{})
	v.e.SetTempDirs(&fakeTempDirs{deletion: func() error {
		<-release
		return errors.New("disk failed")
	}})
	var deletions sync.WaitGroup
	v.e.SetBackground(func(call func()) { deletions.Go(call) })
	logs := v.logLines()
	v.seed(t, task.Done, 1)

	v.tick(t)
	mustOK(t, v.run("lead", "", "status", ""))
	close(release)
	deletions.Wait()

	log := strings.Join(logs(), "\n")
	for _, name := range []string{"worker-t1", "review-t1-0", "review-t1-1"} {
		if line := "removing the temporary folder of " + name + " failed: disk failed"; !strings.Contains(log, line) {
			t.Errorf("log %q, want the line %q", log, line)
		}
	}
}

func TestTheCleanupOfADoneTaskRemovesTheFoldersAndGoesOnWhenARemovalFails(t *testing.T) {
	v := newEnv(t)
	dirs := &fakeTempDirs{err: errors.New("permission denied")}
	v.e.SetTempDirs(dirs)
	logs := v.logLines()
	v.seed(t, task.Done, 1)

	v.tick(t)

	want := []string{"worker-t1", "review-t1-0", "review-t1-1"}
	if !slices.Equal(dirs.setAside, want) {
		t.Fatalf("set aside the folders of %v, want %v", dirs.setAside, want)
	}
	if dir := v.state(t, "t1").Dir; dir != "" {
		t.Errorf("the task keeps the workspace %s", dir)
	}
	log := strings.Join(logs(), "\n")
	for _, name := range want {
		if line := "removing the temporary folder of " + name + " failed: permission denied"; !strings.Contains(log, line) {
			t.Errorf("log %q, want the line %q", log, line)
		}
	}
}

func TestSweepTempDirsKeepsOnlyTheSessionsOfTasksWithAWorkspace(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 1)
	err := v.st.Create(task.Task{ID: "t2", Title: "Title", Description: "Do it.", Goal: "Done.", State: task.Done, Source: "lead"})
	if err != nil {
		t.Fatalf("Create: %s", err)
	}
	dirs := &fakeTempDirs{recorded: []string{"worker-t1", "review-t1-1", "worker-t2", "review-t2-1", "worker-t9", "other"}}
	v.e.SetTempDirs(dirs)
	release := make(chan struct{})
	dirs.deleteSetAside = func() error {
		<-release
		return errors.New("disk failed")
	}
	var deletions sync.WaitGroup
	v.e.SetBackground(func(call func()) { deletions.Go(call) })
	logs := v.logLines()

	err = v.e.SweepTempDirs()
	if err != nil {
		t.Fatalf("SweepTempDirs: %s", err)
	}
	close(release)
	deletions.Wait()

	log := strings.Join(logs(), "\n")
	if line := "removing the temporary folders set aside failed: disk failed"; !strings.Contains(log, line) {
		t.Errorf("log %q, want the line %q", log, line)
	}

	want := []string{"worker-t2", "review-t2-1", "worker-t9", "other"}
	if !slices.Equal(dirs.setAside, want) {
		t.Errorf("set aside the folders of %v, want %v", dirs.setAside, want)
	}
}

// A session whose stop fails may still run, so it keeps its env token.
func TestAFailedStopKeepsTheEnvToken(t *testing.T) {
	v := newEnv(t)
	folder := identity.Folder{Home: v.home}
	v.e.SetAuth(folder)
	v.seed(t, task.Approved, 1)
	issue(t, v, "worker-t1")
	v.l.stopErr = errors.New("stop failed")

	_ = v.e.Tick()

	if folder.Token("worker-t1") == "" {
		t.Error("the env token of a session that may still run is gone")
	}
}

func TestTickStopsNothingAfterAPassWhoseStopsWorked(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Review, 1)
	mustOK(t, v.run("review-t1-1", "t1", "verdict pass", "Good."))

	v.tick(t)
	v.tick(t)

	if want := []string{"worker-t1", "review-t1-0", "review-t1-1"}; !slices.Equal(v.l.stopped, want) {
		t.Fatalf("stopped %v", v.l.stopped)
	}
}

func TestTickEndsTheSessionsOnceMoreWhenTheStopAfterThePassFailed(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Review, 1)
	v.l.stopErr = errors.New("stop failed")
	mustFail(t, v.run("review-t1-1", "t1", "verdict pass", "Good."), "stop failed")
	if s := v.state(t, "t1").State; s != task.Approved {
		t.Fatalf("state %s", s)
	}
	v.l.stopErr = nil

	v.tick(t)
	v.tick(t)

	if want := []string{"worker-t1", "review-t1-0", "review-t1-1"}; !slices.Equal(v.l.stopped, want) {
		t.Fatalf("stopped %v", v.l.stopped)
	}
}

func TestARestartStopsTheSessionsOfAnApprovedTaskOnceMore(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Approved, 1)
	v.tick(t)

	cfg := config.Config{ReviewRounds: 3, MaxWorkers: 2, ResendMinutes: 5, NoteFallbackAfter: 4 * time.Second}
	e := engine.New(v.st, v.l, v.ch, v.ws, cfg, v.clock)
	for range 2 {
		if err := e.Tick(); err != nil {
			t.Fatal(err)
		}
	}

	want := []string{"worker-t1", "review-t1-0", "review-t1-1", "worker-t1", "review-t1-0", "review-t1-1"}
	if !slices.Equal(v.l.stopped, want) {
		t.Fatalf("stopped %v", v.l.stopped)
	}
}

func TestAnApprovedTaskThatIsReopenedAndApprovedAgainIsStoppedAgainAfterAFailedStop(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Approved, 1)
	v.tick(t)
	v.feedback(t, "Fix it.")
	v.tick(t)
	mustOK(t, v.run("worker-t1", "t1", "report done", "Fixed."))
	reviewer := v.l.started[len(v.l.started)-1].Name
	v.l.stopErr = errors.New("stop failed")
	mustFail(t, v.run(reviewer, "t1", "verdict pass", "Good."), "stop failed")
	v.l.stopErr = nil
	v.l.stopped = nil

	v.tick(t)
	if len(v.l.stopped) == 0 {
		t.Fatal("the tick stopped nothing")
	}
	v.l.stopped = nil
	v.tick(t)
	if len(v.l.stopped) != 0 {
		t.Fatalf("the second tick stopped %v", v.l.stopped)
	}
}

// A stop of an approved task that keeps failing waits as a cleanup retry does, and the lead hears of it once.
func TestTheStopsOfAnApprovedTaskBackOffAndTellTheLead(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Approved, 1)
	v.l.stopErr = errors.New("stop failed")

	for range 33 {
		_ = v.e.Tick()
	}

	if v.l.stopCalls != 3 {
		t.Fatalf("stop calls %d", v.l.stopCalls)
	}
	want := []string{"sfy cannot clean up task t1: stop failed"}
	if n := leadNotes(t, v); !slices.Equal(n, want) {
		t.Fatalf("the lead got %q", n)
	}
}

func TestCleanupDoesNotStopASessionThatAFailedStopFoundGone(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Done, 1)
	v.l.stopErr = errors.New("no such window")
	v.l.dead = map[string]bool{"worker-t1": true, "review-t1-0": true, "review-t1-1": true}
	v.ws.removeErr = errors.New("permission denied")

	for range 12 {
		_ = v.e.Tick()
	}

	if v.l.stopCalls != 3 {
		t.Fatalf("stop calls %d", v.l.stopCalls)
	}
}

func TestCleanupDoesNotStopAWorkerThatTheTickFoundGone(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	v.l.dead = map[string]bool{"worker-t1": true}
	v.tick(t)

	mustOK(t, v.run("lead", "", "task cancel", "", "t1"))

	if !slices.Equal(v.l.stopped, []string{"review-t1-0"}) || !slices.Equal(v.ws.removed, []string{"t1"}) {
		t.Fatalf("stopped %v, removed %v", v.l.stopped, v.ws.removed)
	}
}

func TestCleanupStopsAWorkerThatAnAliveCheckFoundRunningAgain(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Working, 0)
	v.l.dead = map[string]bool{"worker-t1": true}
	v.tick(t)
	v.l.dead = nil
	v.after(t, 20*time.Second)

	mustOK(t, v.run("lead", "", "task cancel", "", "t1"))

	if !slices.Equal(v.l.stopped, []string{"worker-t1", "review-t1-0"}) {
		t.Fatalf("stopped %v", v.l.stopped)
	}
}

func TestASessionThatStartsAgainIsStoppedAgain(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Approved, 1)
	v.l.stopErr = errors.New("no such window")
	v.l.dead = map[string]bool{"worker-t1": true, "review-t1-0": true, "review-t1-1": true}
	v.tick(t)
	v.l.stopErr, v.l.dead = nil, nil
	v.feedback(t, "Fix it.")
	v.tick(t)

	mustOK(t, v.run("lead", "", "task cancel", "", "t1"))

	if !slices.Contains(v.l.stopped, "worker-t1") {
		t.Fatalf("stopped %v", v.l.stopped)
	}
}

// slowStop makes each Stop take a while, as a multiplexer command does.
type slowStop struct {
	*fakeLauncher
	delay time.Duration
}

func (s slowStop) Stop(name string) error {
	time.Sleep(s.delay)
	return s.fakeLauncher.Stop(name)
}

// After the first tick ended the sessions of an approved task, a command no longer waits for stops during a tick.
func TestACommandDoesNotWaitForTheSessionsOfAnApprovedTaskAfterTheFirstTick(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Approved, 4)
	// A command's file work takes less than three delays, and a tick that stopped the six sessions again takes six.
	const delay = 200 * time.Millisecond
	cfg := config.Config{ReviewRounds: 3, MaxWorkers: 2, ResendMinutes: 5, NoteFallbackAfter: 4 * time.Second}
	e := engine.New(v.st, slowStop{v.l, delay}, v.ch, v.ws, cfg, v.clock)
	if err := e.Tick(); err != nil {
		t.Fatal(err)
	}

	tickDone := make(chan struct{})
	go func() { _ = e.Tick(); close(tickDone) }()
	time.Sleep(delay / 2)
	began := time.Now()
	a := e.Handle(protocol.Request{Caller: protocol.Caller{Agent: "lead"}, Command: "status"})
	waited := time.Since(began)
	<-tickDone

	mustOK(t, a)
	// The first tick stopped the six sessions, and the second tick stops none.
	if v.l.stopCalls != 6 {
		t.Fatalf("stop calls %d", v.l.stopCalls)
	}
	if waited >= 3*delay {
		t.Fatalf("status answered after %v", waited)
	}
}

// cleanupRun counts the ticks of an engine and records the ticks at which a cleanup try ran.
type cleanupRun struct {
	v     env
	tick  int
	tries []int
}

// failingCleanup seeds a cancelled task whose workspace removal fails, and records each cleanup try.
func failingCleanup(t *testing.T, v env) *cleanupRun {
	t.Helper()
	v.seed(t, task.Cancelled, 0)
	v.ws.removeErr = errors.New("permission denied")
	r := &cleanupRun{v: v}
	v.ws.beforeCheck = func() { r.tries = append(r.tries, r.tick) }
	return r
}

// ticks runs n ticks.
func (r *cleanupRun) ticks(n int) {
	for range n {
		r.tick++
		_ = r.v.e.Tick()
	}
}

// leadNotes returns the bodies of the unread messages of the lead.
func leadNotes(t *testing.T, v env) []string {
	t.Helper()
	var bodies []string
	for _, m := range v.inbox(t, "lead") {
		bodies = append(bodies, m.Body)
	}
	return bodies
}

// A done task whose workspace removal fails keeps its Dir, and the next ticks wait before they stop its sessions again.
// The first tick stops the three sessions of round 1, so three stop calls mean one try.
func TestTickWaitsBeforeItRetriesTheCleanupOfADoneTaskWhoseRemoveFails(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Done, 1)
	v.ws.removeErr = errors.New("permission denied")

	for range 3 {
		_ = v.e.Tick()
	}

	if v.l.stopCalls != 3 || v.state(t, "t1").Dir == "" {
		t.Fatalf("stop calls %d, dir %q", v.l.stopCalls, v.state(t, "t1").Dir)
	}
}

// archive_after counts from when the task became done or cancelled, so no cleanup moves Updated from that time.
// A cleanup that fails at once runs again on the tick two hours later.
func TestCleanupKeepsTheTimeThatTheTaskEnded(t *testing.T) {
	for _, c := range []struct {
		command   string
		from      task.State
		removeErr error
	}{
		{"task complete", task.Approved, nil},
		{"task complete", task.Approved, errors.New("permission denied")},
		{"task cancel", task.Working, nil},
	} {
		v := newEnv(t)
		v.seed(t, c.from, 1)
		ended := v.clock.now
		v.ws.removeErr = c.removeErr
		v.run("lead", "", c.command, "", "t1")
		v.ws.removeErr = nil
		v.clock.now = ended.Add(2 * time.Hour)

		v.tick(t)

		if got := v.state(t, "t1"); got.Dir != "" || !got.Updated.Equal(ended) {
			t.Errorf("%s with remove error %v: dir %q, updated %v", c.command, c.removeErr, got.Dir, got.Updated)
		}
	}
}

// A stop that fails while alive still answers "runs" waits before the next try.
func TestTickWaitsBeforeItRetriesAFailedStopWhileAliveSaysRuns(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Done, 1)
	v.l.stopErr = errors.New("rex: no such window")

	for range 5 {
		_ = v.e.Tick()
	}

	if v.l.stopCalls != 1 {
		t.Fatalf("stop calls %d", v.l.stopCalls)
	}
}

func TestCleanupRetriesWaitLongerAfterEachFailureUpToAboutFiveMinutes(t *testing.T) {
	v := newEnv(t)
	r := failingCleanup(t, v)

	r.ticks(457)

	if want := []int{1, 12, 33, 74, 155, 306, 457}; !slices.Equal(r.tries, want) {
		t.Fatalf("tries at ticks %v, want %v", r.tries, want)
	}
}

func TestTheLeadHearsOnceWhenThreeCleanupRetriesInARowFail(t *testing.T) {
	v := newEnv(t)
	r := failingCleanup(t, v)

	r.ticks(32)
	if n := leadNotes(t, v); len(n) != 0 {
		t.Fatalf("the lead got %q after 32 ticks", n)
	}
	r.ticks(1)
	want := []string{"sfy cannot clean up task t1: permission denied"}
	if n := leadNotes(t, v); !slices.Equal(n, want) {
		t.Fatalf("the lead got %q after 33 ticks", n)
	}
	r.ticks(457 - 33)
	if n := leadNotes(t, v); !slices.Equal(n, want) {
		t.Fatalf("the lead got %q after 457 ticks", n)
	}
}

func TestAChangeToTheTaskResetsTheCleanupBackoff(t *testing.T) {
	v := newEnv(t)
	r := failingCleanup(t, v)
	r.ticks(33)

	v.clock.now = v.clock.now.Add(time.Minute)
	mustOK(t, v.run("lead", "", "task archive", "", "t1"))
	r.ticks(1)
	if len(r.tries) != 4 {
		t.Fatalf("tries %v after the change", r.tries)
	}
	r.ticks(11)
	if len(r.tries) != 5 {
		t.Fatalf("tries %v 11 ticks after the change", r.tries)
	}
	r.ticks(21)
	if len(r.tries) != 6 {
		t.Fatalf("tries %v 32 ticks after the change", r.tries)
	}
	if n := leadNotes(t, v); len(n) != 1 {
		t.Fatalf("the lead got %q", n)
	}
}

func TestASuccessfulCleanupRetryForgetsTheBackoff(t *testing.T) {
	v := newEnv(t)
	r := failingCleanup(t, v)
	r.ticks(12)

	v.ws.removeErr = nil
	r.ticks(21)

	if d := v.state(t, "t1").Dir; d != "" || !slices.Equal(v.ws.removed, []string{"t1"}) {
		t.Fatalf("dir %q, removed %v", d, v.ws.removed)
	}
	if n := leadNotes(t, v); len(n) != 0 {
		t.Fatalf("the lead got %q", n)
	}
}
