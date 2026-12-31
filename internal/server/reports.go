package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/identity"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

// reportSocketName is the name of a report socket in the temporary folder of its session.
const reportSocketName = "sfy.sock"

// SocketPathError reports a Unix socket path that is too long to bind.
type SocketPathError struct {
	Path string
	// Max is the most bytes that a socket path may have on this system.
	Max int
}

func (e *SocketPathError) Error() string {
	return fmt.Sprintf("the socket path %s has %d bytes, and this system allows %d at most", e.Path, len(e.Path), e.Max)
}

// SocketPathLimit is the longest Unix socket path in bytes, with the terminating zero byte.
// macOS allows 104 bytes and Linux 108.
func SocketPathLimit() int {
	if runtime.GOOS == "darwin" {
		return 104
	}
	return 108
}

// ReportSockets gives a session a socket of its own, for a session whose sandbox hides the sfy socket and the session's token.
// A request on that socket runs as that session, and only with the reports, verdicts and inbox of the session's kind.
type ReportSockets struct {
	// home is the factory folder. sessions/<name>/report-socket records each socket, so a later sfy process listens again.
	home string
	log  io.Writer
	eng  *engine.Engine
	// mu guards open.
	mu    sync.Mutex
	open  map[string]net.Listener
	conns *connSet
	wg    sync.WaitGroup
}

// reportRecord is what sfy stores of one report socket.
type reportRecord struct {
	Kind, Task string
	// Dir is the temporary folder of the session.
	Dir string
}

// NewReportSockets returns the report sockets of the factory in home. Call Start before the first request can arrive.
func NewReportSockets(home string, log io.Writer) *ReportSockets {
	return &ReportSockets{home: home, log: log, open: map[string]net.Listener{}, conns: &connSet{open: map[net.Conn]bool{}}}
}

// Start makes eng answer the requests, and listens again for each recorded session.
func (r *ReportSockets) Start(eng *engine.Engine) {
	r.eng = eng
	// A factory without sessions has no folder to read.
	sessions, _ := os.ReadDir(filepath.Join(r.home, "sessions"))
	for _, s := range sessions {
		rec, err := r.read(s.Name())
		// Most sessions have no record.
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil {
			_, err = r.Listen(session.Spec{Name: s.Name(), Kind: rec.Kind, Task: rec.Task}, rec.Dir)
		}
		// The temporary folder is gone, so the session ended.
		if errors.Is(err, os.ErrNotExist) {
			r.Close(s.Name())
			continue
		}
		if err != nil {
			r.logf(s.Name(), err)
		}
	}
}

// logf writes one line about the report socket of the session of name.
func (r *ReportSockets) logf(name string, err error) {
	_, _ = fmt.Fprintf(r.log, "%s report socket of %s: %v\n", time.Now().Format(time.RFC3339), name, err)
}

// Listen opens the report socket of the session of spec in its temporary folder dir, and returns the socket's path.
// It replaces an earlier socket of the same session.
func (r *ReportSockets) Listen(spec session.Spec, dir string) (string, error) {
	path := filepath.Join(dir, reportSocketName)
	if limit := SocketPathLimit(); len(path) >= limit {
		return "", &SocketPathError{Path: path, Max: limit - 1}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stop(spec.Name)
	ln, err := listenAt(dir, path)
	if err != nil {
		return "", fmt.Errorf("report socket: %w", err)
	}
	rec := reportRecord{Kind: spec.Kind, Task: spec.Task, Dir: dir}
	if err := r.write(spec.Name, rec); err != nil {
		_ = ln.Close()
		return "", fmt.Errorf("report socket: %w", err)
	}
	r.open[spec.Name] = ln
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		err := accept(context.Background(), ln, r.conns, &r.wg, func(conn net.Conn) {
			handle(conn, defaultMaxLine, func(req protocol.Request) protocol.Answer { return r.answer(spec, req) })
		})
		if err != nil && !errors.Is(err, net.ErrClosed) {
			r.logf(spec.Name, err)
		}
	}()
	return path, nil
}

// listenAt listens on a socket with mode 0600 at path, which lies in the folder dir.
// The socket gets its mode beside dir, because the session writes in dir and could put a link there before the chmod.
func listenAt(dir, path string) (net.Listener, error) {
	beside := dir + ".new"
	if err := os.Remove(beside); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "unix", beside)
	if err != nil {
		return nil, err
	}
	// Close must not remove a file by the name that the socket had before the rename.
	if unix, ok := ln.(*net.UnixListener); ok {
		unix.SetUnlinkOnClose(false)
	}
	err = os.Chmod(beside, 0o600)
	if err == nil {
		err = os.Rename(beside, path)
	}
	if err != nil {
		_ = ln.Close()
		_ = os.Remove(beside)
		return nil, err
	}
	return ln, nil
}

// answer runs one request of the socket of the session of spec.
func (r *ReportSockets) answer(spec session.Spec, req protocol.Request) protocol.Answer {
	allowed := reportCommands(protocol.Kind(spec.Kind))
	if !slices.Contains(allowed, req.Command) {
		return protocol.Answer{Error: fmt.Sprintf("%q is not for a %s. You may run: %s", req.Command, spec.Kind, strings.Join(allowed, ", "))}
	}
	// The request keeps nothing of its own caller, so no session can name another one.
	req.Caller = protocol.Caller{Agent: spec.Name, Task: spec.Task, Token: identity.Folder{Home: r.home}.Token(spec.Name)}
	return safeHandle(r.eng, req)
}

// reportCommands returns the commands that the report socket of a session of the kind takes, sorted.
func reportCommands(kind protocol.Kind) []string {
	var names []string
	for _, c := range protocol.Commands {
		report := c.Name == "inbox" || strings.HasPrefix(c.Name, "report ") || strings.HasPrefix(c.Name, "verdict ")
		if report && slices.Contains(c.Kinds, kind) {
			names = append(names, c.Name)
		}
	}
	sort.Strings(names)
	return names
}

// Close ends the report socket of the session of name and removes its file. A request that already arrived still gets its answer.
// A session without a report socket needs no Close, and Close then does nothing.
func (r *ReportSockets) Close(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stop(name)
	rec, err := r.read(name)
	if err != nil {
		return
	}
	for _, path := range []string{filepath.Join(rec.Dir, reportSocketName), r.record(name)} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			r.logf(name, err)
		}
	}
}

// stop closes the listener of the session of name. The caller holds mu.
func (r *ReportSockets) stop(name string) {
	if ln := r.open[name]; ln != nil {
		_ = ln.Close()
		delete(r.open, name)
	}
}

// Shutdown closes every socket and waits for the running requests. It keeps the records for the next sfy process.
func (r *ReportSockets) Shutdown() {
	r.mu.Lock()
	for name := range r.open {
		r.stop(name)
	}
	r.mu.Unlock()
	r.conns.closeAll()
	r.wg.Wait()
}

// TempDirs returns d, which also ends the report socket of a session before it takes the session's temporary folder.
// CONTRACT: engine.Engine.SetTempDirs takes an engine.TempDirs.
func (r *ReportSockets) TempDirs(d engine.TempDirs) engine.TempDirs {
	return reportTempDirs{TempDirs: d, reports: r}
}

type reportTempDirs struct {
	engine.TempDirs
	reports *ReportSockets
}

func (d reportTempDirs) SetAside(name string) (func() error, error) {
	d.reports.Close(name)
	return d.TempDirs.SetAside(name)
}

func (r *ReportSockets) record(name string) string {
	return filepath.Join(r.home, "sessions", name, "report-socket")
}

func (r *ReportSockets) read(name string) (reportRecord, error) {
	var rec reportRecord
	b, err := os.ReadFile(r.record(name))
	if err == nil {
		err = json.Unmarshal(b, &rec)
	}
	return rec, err
}

func (r *ReportSockets) write(name string, rec reportRecord) error {
	b, err := json.Marshal(rec)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(r.record(name)), 0o700)
	}
	if err != nil {
		return err
	}
	return os.WriteFile(r.record(name), b, 0o600)
}
