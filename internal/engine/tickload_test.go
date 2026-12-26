package engine_test

import (
	"slices"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// countingStore counts the calls to Tasks.
type countingStore struct {
	store.Store
	loads int
}

func (s *countingStore) Tasks() ([]task.Task, error) {
	s.loads++
	return s.Store.Tasks()
}

func TestATickWithNoTaskWriteLoadsTheTasksOnce(t *testing.T) {
	v := newEnv(t)
	for _, id := range []string{"t1", "t2", "t3"} {
		if err := v.st.Create(task.Task{ID: id, Title: "Title", Description: "Do it.", Goal: "Done.", State: task.Working, Dir: "/work/" + id, Source: "lead", Updated: v.clock.now}); err != nil {
			t.Fatal(err)
		}
	}
	st := &countingStore{Store: v.st}
	// ArchiveAfter is set, so that every step of the tick reads the tasks.
	cfg := config.Config{ReviewRounds: 3, MaxWorkers: 3, ResendMinutes: 5, ArchiveAfter: time.Hour}
	v.e = engine.New(st, v.l, v.ch, v.ws, cfg, v.clock)

	v.tick(t)

	if st.loads != 1 {
		t.Errorf("the tick loaded the tasks %d times, want 1", st.loads)
	}
}

func TestATickChecksTheWorkerThatItStarted(t *testing.T) {
	v := newEnv(t)
	v.queue(t, 1)

	v.tick(t)

	if !slices.Contains(v.l.checked, "worker-t1") {
		t.Errorf("alive checks %v, want one of worker-t1", v.l.checked)
	}
}
