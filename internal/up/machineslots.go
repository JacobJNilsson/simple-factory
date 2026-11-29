package up

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"github.com/JacobJNilsson/simple-factory/internal/agentproc"
	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/server"
	"github.com/JacobJNilsson/simple-factory/internal/store"
)

// Claim locks ~/.sfy/workers.lock and counts the active tasks of each other factory on this machine.
// It returns a nil claim and no error when another factory holds the lock. Every error releases the lock.
func (m machine) Claim() (*engine.MachineClaim, error) {
	lock, err := lockWorkers(m.env("HOME"))
	if err != nil || lock == nil {
		return nil, err
	}
	release := func() { _ = lock.Close() }
	others, err := m.countOthers()
	if err != nil {
		release()
		return nil, err
	}
	return &engine.MachineClaim{Others: others, Release: release}, nil
}

// lockWorkers takes the lock that all factories of the user share, whatever their SFY_HOME.
// It returns a nil file when another process holds the lock. sfy never deletes the file, so two processes never lock different files.
func lockWorkers(userHome string) (*os.File, error) {
	dir := config.DefaultHome(userHome)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "workers.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, nil
		}
		return nil, err
	}
	return f, nil
}

// countOthers maps the name of each other factory with active tasks to their number.
// It leaves out this factory, also when a symbolic link names its folder.
func (m machine) countOthers() (map[string]int, error) {
	homes, err := config.FactoryFolders(m.env("HOME"))
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{config.CanonicalPath(m.home): true}
	out := map[string]int{}
	for _, home := range homes {
		if canonical := config.CanonicalPath(home); !seen[canonical] {
			seen[canonical] = true
			n, err := activeTasks(home)
			if err != nil {
				return nil, err
			}
			if n > 0 {
				name, _ := config.Describe(home, m.env)
				out[name] = n
			}
		}
	}
	return out, nil
}

// activeTasks counts the active tasks of the factory folder home.
// A stopped factory's task counts only while a session of the task still runs, because sfy down and a reboot end its agents.
func activeTasks(home string) (int, error) {
	ids, err := store.Active(home)
	if err != nil || len(ids) == 0 || server.Listens(socket(home)) {
		return len(ids), err
	}
	n := 0
	for _, id := range ids {
		if hasLiveSession(home, id) {
			n++
		}
	}
	return n, nil
}

// hasLiveSession reports whether a process record of a session of the task names a running process.
// The sessions of task t1 are named like worker-t1 and review-t1-2. A record that sfy cannot check counts as running.
func hasLiveSession(home, id string) bool {
	sessions := filepath.Join(home, "sessions")
	for _, pattern := range []string{"*-" + id, "*-" + id + "-*"} {
		records, err := filepath.Glob(filepath.Join(sessions, pattern, agentproc.ProcessFile))
		if err != nil {
			return true
		}
		for _, record := range records {
			if runs(record) {
				return true
			}
		}
	}
	return false
}

// runs reports whether the process record at path names a running process. A missing or malformed record names none.
func runs(path string) bool {
	_, found, err := agentproc.Read(path)
	if err != nil {
		return true
	}
	if !found {
		return false
	}
	gone, err := agentproc.Gone(path)
	return err != nil || !gone
}
