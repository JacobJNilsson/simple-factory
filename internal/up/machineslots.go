package up

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/agentproc"
	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/engine/slots"
	"github.com/JacobJNilsson/simple-factory/internal/server"
	"github.com/JacobJNilsson/simple-factory/internal/store"
)

// Claim locks ~/.sfy/workers.lock and counts the active tasks and reads the shown waits of each other factory on this machine.
// It returns a nil claim and no error when another factory holds the lock. Every error releases the lock.
func (m machine) Claim() (*engine.MachineClaim, error) {
	lock, err := lockWorkers(m.env("HOME"))
	if err != nil || lock == nil {
		return nil, err
	}
	release := func() { _ = lock.Close() }
	others, waits, err := m.readOthers()
	if err != nil {
		release()
		return nil, err
	}
	return &engine.MachineClaim{Others: others, Waits: waits, Release: release}, nil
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

const (
	// slotWaitName is the file in a factory folder that shows the factory's wait for a machine slot.
	slotWaitName = "slot-wait.json"
	// slotWaitFresh is how long after its last write a wait file counts.
	slotWaitFresh = 5 * tickEvery
)

// ShowWait writes the wait of this factory to its folder, or removes the file for a nil wait.
// It writes a temporary file and renames it, so a reader never sees half a file.
func (m machine) ShowWait(w *slots.Wait) error {
	path := filepath.Join(m.home, slotWaitName)
	if w == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	data, err := json.Marshal(w)
	if err != nil {
		return err
	}
	tmp := filepath.Join(m.home, "."+slotWaitName+".tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// readWait returns the wait that the factory folder home shows.
// It returns false for a missing, old or malformed file.
func readWait(home string) (slots.Wait, bool) {
	path := filepath.Join(home, slotWaitName)
	info, err := os.Stat(path)
	if err != nil || time.Since(info.ModTime()) > slotWaitFresh {
		return slots.Wait{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return slots.Wait{}, false
	}
	var w slots.Wait
	if json.Unmarshal(data, &w) != nil {
		return slots.Wait{}, false
	}
	return w, true
}

// readOthers maps the name of each other factory with active tasks to their number,
// and the name of each other factory that shows a wait to its wait.
// It leaves out this factory, also when a symbolic link names its folder.
func (m machine) readOthers() (map[string]int, map[string]slots.Wait, error) {
	homes, err := config.FactoryFolders(m.env("HOME"))
	if err != nil {
		return nil, nil, err
	}
	seen := map[string]bool{config.CanonicalPath(m.home): true}
	counts := map[string]int{}
	waits := map[string]slots.Wait{}
	for _, home := range homes {
		canonical := config.CanonicalPath(home)
		if seen[canonical] {
			continue
		}
		seen[canonical] = true
		n, err := activeTasks(home)
		if err != nil {
			return nil, nil, err
		}
		wait, waiting := readWait(home)
		if n == 0 && !waiting {
			continue
		}
		name, _ := config.Describe(home, m.env)
		if n > 0 {
			counts[name] = n
		}
		if waiting {
			waits[name] = wait
		}
	}
	return counts, waits, nil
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
