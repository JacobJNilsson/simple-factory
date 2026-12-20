package up

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/agentproc"
	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine/slots"
	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// A claim counts all active tasks of a running factory, and only the tasks with a running session of a stopped one.
// One lock in ~/.sfy serves every factory, so two factories never start workers at the same time.

// shortHome returns a user home whose socket paths stay within the system limit.
func shortHome(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "fm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	home, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return home
}

// addTasks creates a task in the factory folder home for each id, in the given state.
func addTasks(t *testing.T, home string, states map[string]task.State) {
	t.Helper()
	for id, state := range states {
		if err := store.Files(home).Create(task.Task{ID: id, Title: "Title", Description: "Do it.", Goal: "Done.", State: state, Source: "lead"}); err != nil {
			t.Fatal(err)
		}
	}
}

// writeRecord writes the process record of the session in the factory folder home.
func writeRecord(t *testing.T, home, session string, r agentproc.Record) {
	t.Helper()
	dir := filepath.Join(home, "sessions", session)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := agentproc.Write(filepath.Join(dir, agentproc.ProcessFile), r); err != nil {
		t.Fatal(err)
	}
}

// sleeper starts a process that runs until the test ends, and returns its record.
func sleeper(t *testing.T) agentproc.Record {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	r, err := agentproc.Of(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// endedPid returns the pid of a process that has ended.
func endedPid(t *testing.T) int {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

// listen makes the factory folder home look like a running factory until the test ends.
func listen(t *testing.T, home string) {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "unix", socket(home))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
}

func claimOthers(t *testing.T, m machine) map[string]int {
	t.Helper()
	claim, err := m.Claim()
	if err != nil || claim == nil {
		t.Fatalf("Claim = %v, %v", claim, err)
	}
	claim.Release()
	return claim.Others
}

func TestAClaimCountsARunningFactoryFullyAndAStoppedOneByItsSessions(t *testing.T) {
	home := shortHome(t)
	web := filepath.Join(config.FactoriesDir(home), "web")
	addTasks(t, web, map[string]task.State{"t1": task.Working, "t2": task.Review, "t3": task.Queued})
	listen(t, web)
	api := filepath.Join(config.FactoriesDir(home), "api")
	addTasks(t, api, map[string]task.State{
		"t1": task.Working, "t10": task.Working, "t2": task.Review, "t3": task.Working, "t4": task.Feedback, "t5": task.Working, "t6": task.Queued,
	})
	self, err := agentproc.Self()
	if err != nil {
		t.Fatal(err)
	}
	writeRecord(t, api, "worker-t10", sleeper(t))
	writeRecord(t, api, "review-t2-1", sleeper(t))
	writeRecord(t, api, "worker-t3", agentproc.Record{Pid: endedPid(t), Start: self.Start})
	writeRecord(t, api, "worker-t4", agentproc.Record{Pid: self.Pid, Start: "Mon Jan  1 00:00:00 2001"})
	writeRecord(t, api, "worker-t6", sleeper(t))

	got := claimOthers(t, machine{home: config.DefaultHome(home), env: factoryTestEnv(home, "")})

	// The running web counts t1 and t2. In the stopped api, t10 and t2 have a running session, and t1 has none.
	if want := map[string]int{"web": 2, "api": 2}; !reflect.DeepEqual(got, want) {
		t.Errorf("Others = %v, want %v", got, want)
	}
}

func TestAClaimLeavesOutItsOwnFactoryAndSharesOneLock(t *testing.T) {
	home := shortHome(t)
	api := filepath.Join(config.FactoriesDir(home), "api")
	for _, folder := range []string{api, config.DefaultHome(home)} {
		addTasks(t, folder, map[string]task.State{"t1": task.Working})
		listen(t, folder)
	}
	link := filepath.Join(home, "link")
	if err := os.Symlink(api, link); err != nil {
		t.Fatal(err)
	}
	elsewhere := filepath.Join(home, "elsewhere")
	throughLink := machine{home: link, env: factoryTestEnv(home, link)}
	outside := machine{home: elsewhere, env: factoryTestEnv(home, elsewhere)}

	if got := claimOthers(t, throughLink); !reflect.DeepEqual(got, map[string]int{"default": 1}) {
		t.Errorf("Others through a link = %v, want only default", got)
	}
	held, err := outside.Claim()
	if err != nil || held == nil {
		t.Fatalf("Claim = %v, %v", held, err)
	}
	defer held.Release()
	if want := map[string]int{"default": 1, "api": 1}; !reflect.DeepEqual(held.Others, want) {
		t.Errorf("Others outside ~/.sfy = %v, want %v", held.Others, want)
	}
	if claim, err := throughLink.Claim(); claim != nil || err != nil {
		t.Errorf("Claim while another factory holds the lock = %v, %v, want nil and no error", claim, err)
	}
}

// A claim after Release works in the test above, because claimOthers releases its claim.
func TestAFailedScanReleasesTheLock(t *testing.T) {
	home := shortHome(t)
	m := machine{home: config.DefaultHome(home), env: factoryTestEnv(home, "")}
	if err := os.MkdirAll(config.DefaultHome(home), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.FactoriesDir(home), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := m.Claim(); err == nil {
		t.Fatal("want an error for a factories file that is no folder")
	}

	if err := os.Remove(config.FactoriesDir(home)); err != nil {
		t.Fatal(err)
	}
	claimOthers(t, m)
}

// factoryAt returns the machine of the factory folder named name below the user's home.
func factoryAt(home, name string) machine {
	dir := filepath.Join(config.FactoriesDir(home), name)
	return machine{home: dir, env: factoryTestEnv(home, dir)}
}

func TestAClaimReturnsTheWaitThatAnotherFactoryShows(t *testing.T) {
	home := shortHome(t)
	web, api := factoryAt(home, "web"), factoryAt(home, "api")
	for _, m := range []machine{web, api} {
		if err := os.MkdirAll(m.home, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	since := time.Date(2026, 12, 20, 10, 0, 0, 123456789, time.UTC)
	want := slots.Wait{MachineCap: 6, Since: since}

	if err := web.ShowWait(&want); err != nil {
		t.Fatal(err)
	}

	claim, err := api.Claim()
	if err != nil || claim == nil {
		t.Fatalf("Claim = %v, %v", claim, err)
	}
	claim.Release()
	if got := claim.Waits["web"]; !got.Since.Equal(since) || got.MachineCap != 6 || len(claim.Waits) != 1 {
		t.Errorf("Waits = %+v, want web with %+v", claim.Waits, want)
	}
}

func TestAClaimLeavesOutAnOldOrMalformedWait(t *testing.T) {
	home := shortHome(t)
	web, api := factoryAt(home, "web"), factoryAt(home, "api")
	for _, m := range []machine{web, api} {
		if err := os.MkdirAll(m.home, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(web.home, slotWaitName)
	if err := web.ShowWait(&slots.Wait{MachineCap: 6, Since: time.Now()}); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}

	if got := claimWaits(t, api); len(got) != 0 {
		t.Errorf("Waits with an old file = %+v, want none", got)
	}

	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := claimWaits(t, api); len(got) != 0 {
		t.Errorf("Waits with a malformed file = %+v, want none", got)
	}
}

func TestShowWaitWithNilRemovesTheFileAndNeedsNoFile(t *testing.T) {
	home := shortHome(t)
	web := factoryAt(home, "web")
	if err := os.MkdirAll(web.home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := web.ShowWait(&slots.Wait{MachineCap: 6, Since: time.Now()}); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err := web.ShowWait(nil); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := os.Stat(filepath.Join(web.home, slotWaitName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Stat = %v, want the file gone", err)
	}
}

func claimWaits(t *testing.T, m machine) map[string]slots.Wait {
	t.Helper()
	claim, err := m.Claim()
	if err != nil || claim == nil {
		t.Fatalf("Claim = %v, %v", claim, err)
	}
	claim.Release()
	return claim.Waits
}
