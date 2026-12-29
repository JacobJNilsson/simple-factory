package up

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/session"
	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
	"github.com/JacobJNilsson/simple-factory/internal/workspace"
)

// Two factories on one machine share max_workers_machine, also when they tick at the same time.

// heldLauncher holds its first session start open until release closes, and closes entered when that start begins.
// A launcher with nil channels starts at once.
type heldLauncher struct{ entered, release chan struct{} }

func (l heldLauncher) Start(session.Spec) error {
	if l.entered != nil {
		close(l.entered)
		<-l.release
	}
	return nil
}
func (heldLauncher) Resumes(session.Spec) bool   { return false }
func (heldLauncher) Send(string, string) error   { return nil }
func (heldLauncher) Alive(string) (bool, error)  { return true, nil }
func (heldLauncher) Ready(string) bool           { return true }
func (heldLauncher) Stop(string) error           { return nil }
func (heldLauncher) Notify(string, string) error { return nil }
func (heldLauncher) Escape(string) error         { return nil }
func (heldLauncher) RefusedCommand(string) bool  { return false }

func TestTwoFactoriesStartOneTaskUnderAMachineCapOfOne(t *testing.T) {
	home := shortHome(t)
	env := factoryTestEnv(home, "")
	cfg := config.Config{ReviewRounds: 3, MaxWorkers: 2, MaxWorkersMachine: 1, ResendMinutes: 5}
	held := heldLauncher{entered: make(chan struct{}), release: make(chan struct{})}
	engines := map[string]*engine.Engine{}
	for name, l := range map[string]heldLauncher{"web": held, "api": {}} {
		folder := filepath.Join(config.FactoriesDir(home), name)
		addTasks(t, folder, map[string]task.State{"t1": task.Queued})
		listen(t, folder)
		engines[name] = engine.New(store.Files(folder), l, nil, workspace.New(folder), cfg, fixedClock{})
		engines[name].SetMachineSlots(machine{home: folder, env: env})
	}
	ticked := make(chan error)

	go func() { ticked <- engines["web"].Tick() }()
	<-held.entered
	apiErr := engines["api"].Tick()
	close(held.release)
	webErr := <-ticked

	if webErr != nil || apiErr != nil {
		t.Fatalf("Tick = %v and %v", webErr, apiErr)
	}
	if got := states(t, home); got != [2]task.State{task.Working, task.Queued} {
		t.Fatalf("web and api t1 = %v, want working and queued", got)
	}
	if ans := engines["web"].Handle(protocol.Request{Caller: protocol.Caller{Agent: "lead"}, Command: "task cancel", Args: []string{"t1"}}); !ans.OK {
		t.Fatal(ans.Error)
	}
	if err := engines["api"].Tick(); err != nil {
		t.Fatal(err)
	}
	if got := states(t, home); got != [2]task.State{task.Cancelled, task.Working} {
		t.Errorf("web and api t1 = %v, want cancelled and working", got)
	}
}

func TestAFreedSlotGoesToTheWaitingFactoryWithFewerTasks(t *testing.T) {
	home := shortHome(t)
	env := factoryTestEnv(home, "")
	cfg := config.Config{ReviewRounds: 3, MaxWorkers: 4, MaxWorkersMachine: 3, ResendMinutes: 5}
	engines := map[string]*engine.Engine{}
	folders := map[string]string{}
	for name, states := range map[string]map[string]task.State{
		"web": {"t1": task.Queued, "t2": task.Working, "t3": task.Working, "t4": task.Working},
		"api": {"t1": task.Queued},
	} {
		folders[name] = filepath.Join(config.FactoriesDir(home), name)
		addTasks(t, folders[name], states)
		listen(t, folders[name])
		engines[name] = engine.New(store.Files(folders[name]), heldLauncher{}, nil, workspace.New(folders[name]), cfg, fixedClock{})
		engines[name].SetMachineSlots(machine{home: folders[name], env: env})
	}
	for _, name := range []string{"web", "api"} {
		if err := engines[name].Tick(); err != nil {
			t.Fatalf("Tick of %s = %v", name, err)
		}
	}
	ended, err := store.Files(folders["web"]).Task("t2")
	if err != nil {
		t.Fatal(err)
	}
	ended.State = task.Done
	if err := store.Files(folders["web"]).Save(ended); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"web", "api"} {
		if err := engines[name].Tick(); err != nil {
			t.Fatalf("Tick of %s = %v", name, err)
		}
	}

	if got := states(t, home); got != [2]task.State{task.Queued, task.Working} {
		t.Errorf("web and api t1 = %v, want queued and working", got)
	}
}

// stepClock is a clock that a test sets.
type stepClock struct{ now time.Time }

func (c stepClock) Now() time.Time { return c.now }

func TestAFreedSlotGoesToTheFactoryThatWaitedLonger(t *testing.T) {
	home := shortHome(t)
	env := factoryTestEnv(home, "")
	cfg := config.Config{ReviewRounds: 3, MaxWorkers: 2, MaxWorkersMachine: 1, ResendMinutes: 5}
	folder := func(name string) string { return filepath.Join(config.FactoriesDir(home), name) }
	addTasks(t, folder("db"), map[string]task.State{"t1": task.Working})
	listen(t, folder("db"))
	begin := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	engines := map[string]*engine.Engine{}
	for name, since := range map[string]time.Time{"api": begin, "web": begin.Add(time.Minute)} {
		addTasks(t, folder(name), map[string]task.State{"t1": task.Queued})
		listen(t, folder(name))
		engines[name] = engine.New(store.Files(folder(name)), heldLauncher{}, nil, workspace.New(folder(name)), cfg, stepClock{since})
		engines[name].SetMachineSlots(machine{home: folder(name), env: env})
	}
	for _, name := range []string{"api", "web"} {
		if err := engines[name].Tick(); err != nil {
			t.Fatalf("Tick of %s = %v", name, err)
		}
	}
	ended, err := store.Files(folder("db")).Task("t1")
	if err != nil {
		t.Fatal(err)
	}
	ended.State = task.Done
	if err := store.Files(folder("db")).Save(ended); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"web", "api"} {
		if err := engines[name].Tick(); err != nil {
			t.Fatalf("Tick of %s = %v", name, err)
		}
		if name == "web" && states(t, home) != [2]task.State{task.Queued, task.Queued} {
			t.Fatalf("web and api t1 = %v after the tick of web, want both queued", states(t, home))
		}
	}

	if got := states(t, home); got != [2]task.State{task.Queued, task.Working} {
		t.Errorf("web and api t1 = %v, want queued and working", got)
	}
}

func TestAnotherFactorysGoneTaskDoesNotCountTowardTheMachineCap(t *testing.T) {
	home := shortHome(t)
	web := filepath.Join(config.FactoriesDir(home), "web")
	gone := task.Task{ID: "t1", Title: "Title", Description: "Do it.", Goal: "Done.", State: task.Working, Source: "lead", Gone: "worker-t1"}
	if err := store.Files(web).Create(gone); err != nil {
		t.Fatal(err)
	}
	listen(t, web)
	api := filepath.Join(config.FactoriesDir(home), "api")
	addTasks(t, api, map[string]task.State{"t1": task.Queued})
	listen(t, api)
	cfg := config.Config{ReviewRounds: 3, MaxWorkers: 2, MaxWorkersMachine: 1, ResendMinutes: 5}
	e := engine.New(store.Files(api), heldLauncher{}, nil, workspace.New(api), cfg, fixedClock{})
	e.SetMachineSlots(machine{home: api, env: factoryTestEnv(home, "")})

	err := e.Tick()

	if err != nil {
		t.Fatal(err)
	}
	if got := states(t, home); got != [2]task.State{task.Working, task.Working} {
		t.Errorf("web and api t1 = %v, want both working", got)
	}
}

// states returns the state of task t1 in the factories web and api.
func states(t *testing.T, home string) [2]task.State {
	t.Helper()
	var out [2]task.State
	for i, name := range []string{"web", "api"} {
		tk, err := store.Files(filepath.Join(config.FactoriesDir(home), name)).Task("t1")
		if err != nil {
			t.Fatal(err)
		}
		out[i] = tk.State
	}
	return out
}
