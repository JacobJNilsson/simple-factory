package engine_test

import (
	"context"
	"fmt"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// benchOldTasks is the number of archived tasks in the factory of BenchmarkTick.
const benchOldTasks = 1000

// countingLauncher counts the alive checks and starts one real process for each, as a real check does.
type countingLauncher struct {
	*fakeLauncher
	checks int
}

func (l *countingLauncher) Alive(name string) (bool, error) {
	l.checks++
	if err := exec.CommandContext(context.Background(), "sh", "-c", "true").Run(); err != nil {
		return false, err
	}
	return l.fakeLauncher.Alive(name)
}

// cpuTime returns the user and system CPU of this process and of its ended children.
func cpuTime(b *testing.B) time.Duration {
	b.Helper()
	var total int64
	for _, who := range []int{syscall.RUSAGE_SELF, syscall.RUSAGE_CHILDREN} {
		var u syscall.Rusage
		if err := syscall.Getrusage(who, &u); err != nil {
			b.Fatal(err)
		}
		total += u.Utime.Nano() + u.Stime.Nano()
	}
	return time.Duration(total)
}

// BenchmarkTick measures one tick of a factory with old tasks, without and with working tasks.
func BenchmarkTick(b *testing.B) {
	for _, c := range []struct {
		name    string
		working int
	}{{"idle", 0}, {"busy", 2}} {
		b.Run(c.name, func(b *testing.B) { benchTick(b, c.working) })
	}
}

func benchTick(b *testing.B, working int) {
	st := store.Files(b.TempDir())
	clock := &fakeClock{now: time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)}
	for i := 1; i <= benchOldTasks+working; i++ {
		id := fmt.Sprintf("t%d", i)
		tk := task.Task{ID: id, Title: "Title", Description: "Do it.", Goal: "Done.", State: task.Done, Archived: true, Source: "lead", Updated: clock.now}
		if i > benchOldTasks {
			tk.State, tk.Archived, tk.Dir = task.Working, false, "/work/"+id
		}
		if err := st.Create(tk); err != nil {
			b.Fatal(err)
		}
	}
	l := &countingLauncher{fakeLauncher: &fakeLauncher{}}
	cfg := config.Config{ReviewRounds: 3, MaxWorkers: 2, ResendMinutes: 5, ArchiveAfter: 24 * time.Hour}
	e := engine.New(st, l, &fakeChannel{}, &fakeWorkspaces{}, cfg, clock)
	engine.ApplyHooksInline(e)

	start := cpuTime(b)
	for b.Loop() {
		clock.now = clock.now.Add(2 * time.Second)
		if err := e.Tick(); err != nil {
			b.Fatal(err)
		}
	}
	perTick := float64(cpuTime(b)-start) / float64(time.Millisecond) / float64(b.N)

	b.ReportMetric(perTick, "cpu-ms/tick")
	b.ReportMetric(float64(l.checks)/float64(b.N), "alive/tick")
	b.ReportMetric(perTick/2000, "cores")
}
