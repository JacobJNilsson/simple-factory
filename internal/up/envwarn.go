package up

import (
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/factoryenv"
	"github.com/JacobJNilsson/simple-factory/internal/store"
)

// newEngine returns the engine of the factory of p, which also sends the lead what the launcher of p warns of.
func newEngine(p parts, ws engine.Workspaces) *engine.Engine {
	eng := engine.New(store.Files(p.home), p.launcher, p.launcher, ws, p.cfg, systemClock{})
	p.envWarner.tell = eng.TellLead
	return eng
}

// envWarner takes the launcher's warning of a refused env file once per change of the file.
type envWarner struct {
	home string
	log  io.Writer
	// tell sends the lead a message. It is nil in a process with no engine, such as a plain sfy up, which then only logs.
	tell func(text string)
	mu   sync.Mutex
	seen string
}

func (w *envWarner) warn(text string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	change := text
	if info, err := os.Lstat(factoryenv.Path(w.home)); err == nil {
		change = fmt.Sprint(info.ModTime().UnixNano(), info.Mode(), text)
	}
	if change == w.seen {
		return
	}
	w.seen = change
	_, _ = fmt.Fprintf(w.log, "%s %s\n", time.Now().Format(time.RFC3339), text)
	if w.tell != nil {
		w.tell(text)
	}
}
