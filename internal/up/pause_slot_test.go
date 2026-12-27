package up

import (
	"path/filepath"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/pause"
	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
	"github.com/JacobJNilsson/simple-factory/internal/workspace"
)

func TestAPausedFactoryCountsNoSlot(t *testing.T) {
	home := shortHome(t)
	cfg := config.Config{ReviewRounds: 3, MaxWorkers: 2, MaxWorkersMachine: 2, ResendMinutes: 5}
	folder := filepath.Join(config.FactoriesDir(home), "web")
	addTasks(t, folder, map[string]task.State{"t1": task.Working, "t2": task.Review})
	e := engine.New(store.Files(folder), heldLauncher{}, nil, workspace.New(folder), cfg, fixedClock{})
	e.SetMachineSlots(machine{home: folder, env: factoryTestEnv(home, "")})
	e.SetPause(func() (pause.Pause, bool) { return pause.ReadOwn(folder) })
	if _, err := pause.Write(folder, pause.Pause{Since: fixedClock{}.Now(), By: pause.Operator}); err != nil {
		t.Fatal(err)
	}

	if err := e.Tick(); err != nil {
		t.Fatal(err)
	}

	// The count of another factory reads the same ids.
	if ids, err := store.Active(folder); err != nil || len(ids) != 0 {
		t.Fatalf("active tasks %v, %v", ids, err)
	}
}
