// Package server carries sfy commands from the CLI to the engine over a Unix socket.
package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

// NotRunningError reports that nothing listens on the socket.
type NotRunningError struct {
	Socket string
}

func (e *NotRunningError) Error() string {
	return fmt.Sprintf("the sfy process does not run (no server on %s). Start it with: sfy", e.Socket)
}

// ErrAlreadyRunning reports that another sfy process holds the socket folder's lock.
var ErrAlreadyRunning = errors.New("a sfy process already runs")

// ErrNotOwner reports that the socket folder belongs to another user.
var ErrNotOwner = errors.New("the socket folder is not yours")

// defaultMaxLine limits the size of one request or answer line.
const defaultMaxLine = 16 << 20

const (
	// readTimeout limits how long a client may take to send its request line.
	readTimeout = 30 * time.Second
	// callTimeout limits a whole exchange in Call. The engine may take minutes to clone or start a session.
	callTimeout = 10 * time.Minute
	// acceptPause is the wait before Serve retries after a temporary Accept error.
	acceptPause = 50 * time.Millisecond
)

// HeldLock is the lock of one socket folder. The sfy process that serves the folder holds it until the process ends.
type HeldLock struct {
	file *os.File
	dir  string
}

// Lock makes the socket folder dir one that only the user can open, and takes its lock.
// It fails with ErrAlreadyRunning while another process holds the lock, and with ErrNotOwner for a folder of another user.
func Lock(dir string) (*HeldLock, error) {
	if err := secureDir(dir); err != nil {
		return nil, err
	}
	f, err := takeLock(filepath.Join(dir, "sfy.lock"))
	if err != nil {
		return nil, err
	}
	return &HeldLock{file: f, dir: dir}, nil
}

// Close releases the lock.
func (l *HeldLock) Close() error { return l.file.Close() }

// Serve answers requests on the Unix socket until ctx ends, and calls eng.Tick every tick.
// The caller holds lock, the lock of the socket's folder, and closes it after Serve returns.
// The features request reports release as the release of this process.
func Serve(ctx context.Context, lock *HeldLock, socket string, eng *engine.Engine, tick time.Duration, log io.Writer, release string) error {
	return serve(ctx, lock, socket, eng, tick, log, release, defaultMaxLine, nil)
}

// serve is Serve with a seam for tests. It sets the request size limit. A non-nil wrap replaces the listener after it starts.
func serve(ctx context.Context, lock *HeldLock, socket string, eng *engine.Engine, tick time.Duration, log io.Writer, release string, maxLine int, wrap func(net.Listener) net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	pidPath := filepath.Join(lock.dir, pidName)
	if err := os.WriteFile(pidPath, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		return err
	}
	defer func() { _ = os.Remove(pidPath) }()
	if err := clearStale(socket); err != nil {
		return err
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "unix", socket)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(socket) }()
	if err := os.Chmod(socket, 0o600); err != nil {
		_ = ln.Close()
		return err
	}

	if wrap != nil {
		ln = wrap(ln)
	}
	conns := &connSet{open: map[net.Conn]bool{}}
	var wg sync.WaitGroup
	go func() {
		<-ctx.Done()
		_ = ln.Close()
		conns.closeAll()
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		tickLoop(ctx, eng, tick, log)
	}()
	// Cancel first, so the tick loop and the closer stop on every return path.
	// Shutdown also waits for a Handle that still runs, so a hung engine call delays it.
	defer func() {
		cancel()
		wg.Wait()
	}()
	return accept(ctx, ln, conns, &wg, func(conn net.Conn) {
		req, ans := handle(conn, maxLine, func(req protocol.Request) protocol.Answer { return answer(eng, release, req) })
		// The answer is written, so the connection can close with the process.
		// A probe or another request must not end the server, because it could close the connection of sfy down before its answer.
		if req.Command == "down" && ans.OK && eng.Stopping() {
			cancel()
		}
	})
}

// accept runs serve for each connection of ln in a goroutine of wg, and closes the connection after serve.
// It returns nil when ctx ends, and the error of an Accept that no retry can fix.
func accept(ctx context.Context, ln net.Listener, conns *connSet, wg *sync.WaitGroup, serve func(net.Conn)) error {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if retryable(err) {
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(acceptPause):
				}
				continue
			}
			return err
		}
		if !conns.add(conn) {
			_ = conn.Close()
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer conns.remove(conn)
			serve(conn)
		}()
	}
}

// retryable reports whether an Accept error is temporary, such as running out of file descriptors.
func retryable(err error) bool {
	return errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) || errors.Is(err, syscall.ECONNABORTED)
}

// connSet tracks open connections so that shutdown can close them.
type connSet struct {
	mu     sync.Mutex
	open   map[net.Conn]bool
	closed bool
}

// add registers a connection. It returns false after closeAll, and the caller must close the connection.
func (s *connSet) add(c net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	s.open[c] = true
	return true
}

func (s *connSet) remove(c net.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.open, c)
}

func (s *connSet) closeAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for c := range s.open {
		_ = c.Close()
	}
}

// secureDir creates the socket folder, requires that the current user owns it, and narrows it to 0700.
// A 0700 folder closes the window between Listen and Chmod on the socket.
func secureDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("cannot read the owner of %s", dir)
	}
	if int(st.Uid) != os.Getuid() {
		return fmt.Errorf("%w: %s belongs to user %d, you are user %d. Use a folder you own", ErrNotOwner, dir, st.Uid, os.Getuid())
	}
	if info.Mode().Perm()&^0o700 != 0 {
		return os.Chmod(dir, 0o700)
	}
	return nil
}

// pidName is the file next to the lock that holds the pid of the running sfy process.
const pidName = "sfy.pid"

// HolderPid returns the pid of the sfy process that runs for the factory folder dir.
// The lock decides. A pid file that no lock backs is stale, so a reused pid is never returned.
func HolderPid(dir string) (int, bool) {
	lock, err := takeLock(filepath.Join(dir, "sfy.lock"))
	if err == nil {
		_ = lock.Close()
		return 0, false
	}
	if !errors.Is(err, ErrAlreadyRunning) {
		return 0, false
	}
	b, err := os.ReadFile(filepath.Join(dir, pidName))
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	return pid, err == nil && pid > 0
}

// takeLock locks the file for as long as the returned file stays open.
func takeLock(path string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Clean(path), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("%w (lock %s)", ErrAlreadyRunning, path)
		}
		return nil, err
	}
	return f, nil
}

// clearStale removes a leftover socket file. The caller holds the lock, so no server owns the file.
// Any other kind of file at the path stays, and clearStale fails.
func clearStale(socket string) error {
	info, err := os.Lstat(socket)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("%s exists and is not a socket. Remove it or choose another folder", socket)
	}
	return os.Remove(socket)
}

func tickLoop(ctx context.Context, eng *engine.Engine, tick time.Duration, log io.Writer) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := engine.Safely(eng.Tick); err != nil {
				_, _ = fmt.Fprintf(log, "%s tick: %v\n", time.Now().Format(time.RFC3339), err)
			}
		}
	}
}

// safeHandle runs one command and turns a panic into an error answer, so the server goes on.
func safeHandle(eng *engine.Engine, req protocol.Request) (ans protocol.Answer) {
	defer func() {
		if r := recover(); r != nil {
			ans = protocol.Answer{Error: fmt.Sprintf("internal error: panic: %v", r)}
		}
	}()
	return eng.Handle(req)
}

var errTooLarge = errors.New("request too large")

// answer runs one request of the sfy socket.
// It answers the features request itself and checks no token, because the socket has mode 0600 and the answer holds no secret.
func answer(eng *engine.Engine, release string, req protocol.Request) protocol.Answer {
	switch req.Command {
	case protocol.FeaturesCommand:
		return featuresAnswer(release)
	case protocol.PauseProbeCommand:
		return protocol.Answer{OK: true}
	}
	return safeHandle(eng, req)
}

// handle reads one request of conn, writes the answer that answer gives for it, and closes conn.
func handle(conn net.Conn, maxLine int, answer func(protocol.Request) protocol.Answer) (protocol.Request, protocol.Answer) {
	defer func() { _ = conn.Close() }()
	// The deadline covers the request only. The engine may take minutes to answer.
	_ = conn.SetReadDeadline(time.Now().Add(readTimeout))
	var req protocol.Request
	var ans protocol.Answer
	line, err := readLine(conn, maxLine)
	if err == nil {
		err = json.Unmarshal(line, &req)
	}
	_ = conn.SetReadDeadline(time.Time{})
	switch {
	case errors.Is(err, errTooLarge):
		ans = protocol.Answer{Error: errTooLarge.Error()}
	case err != nil:
		ans = protocol.Answer{Error: fmt.Sprintf("bad request: %v", err)}
	default:
		ans = answer(req)
	}
	_ = json.NewEncoder(conn).Encode(ans)
	if errors.Is(err, errTooLarge) {
		// Drain the rest briefly, so that closing with unread data does not reset the answer.
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		_, _ = io.Copy(io.Discard, conn)
	}
	return req, ans
}

// featuresAnswer reports the release and the features of this process as a JSON document.
func featuresAnswer(release string) protocol.Answer {
	var b strings.Builder
	if err := protocol.WriteJSON(&b, protocol.Build{Release: release, Features: protocol.Features()}); err != nil {
		return protocol.Answer{Error: fmt.Sprintf("internal error: %v", err)}
	}
	return protocol.Answer{OK: true, Text: b.String(), JSON: true}
}

// AskBuild asks the process on socket for its release and features.
// A process that is too old to know the request, or that gives no answer within timeout, gives an empty Build and no error.
func AskBuild(socket string, timeout time.Duration) (protocol.Build, error) {
	ans, err := CallWithin(socket, protocol.Request{Command: protocol.FeaturesCommand, JSON: true}, timeout)
	if errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return protocol.Build{}, nil
	}
	if err != nil || !ans.OK {
		return protocol.Build{}, err
	}
	var b protocol.Build
	if err := json.Unmarshal([]byte(ans.Text), &b); err != nil {
		return protocol.Build{}, fmt.Errorf("bad features answer: %w", err)
	}
	return b, nil
}

// readLine reads one line of at most maxLine bytes.
func readLine(r io.Reader, maxLine int) ([]byte, error) {
	br := bufio.NewReaderSize(io.LimitReader(r, int64(maxLine)+1), 64<<10)
	line, err := br.ReadBytes('\n')
	if len(line) > maxLine {
		return nil, errTooLarge
	}
	return line, err
}

// Call sends one request to the server on socket and returns its answer.
func Call(socket string, req protocol.Request) (protocol.Answer, error) {
	return CallWithin(socket, req, callTimeout)
}

// Ping sends a status request and fails when no answer comes within timeout.
func Ping(socket string, timeout time.Duration) error {
	ans, err := CallWithin(socket, protocol.Request{Command: "status"}, timeout)
	if err != nil {
		return err
	}
	if !ans.OK {
		return errors.New(strings.TrimSpace(ans.Error))
	}
	return nil
}

// Listens reports whether a server accepts connections on socket. It sends nothing, so a busy engine does not delay it.
// It is false only for a missing socket or a refused connection, so any other failure counts the server as running.
func Listens(socket string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", socket)
	if err == nil {
		_ = conn.Close()
		return true
	}
	return !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ECONNREFUSED)
}

// CallWithin is Call with timeout as the limit of the whole exchange, from the dial to the answer.
func CallWithin(socket string, req protocol.Request, timeout time.Duration) (protocol.Answer, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", socket)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
			return protocol.Answer{}, &NotRunningError{Socket: socket}
		}
		return protocol.Answer{}, err
	}
	defer func() { _ = conn.Close() }()
	// The dial and the exchange share one limit.
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return protocol.Answer{}, err
	}
	line, err := readLine(conn, defaultMaxLine)
	if err != nil {
		return protocol.Answer{}, fmt.Errorf("read answer: %w", err)
	}
	var ans protocol.Answer
	if err := json.Unmarshal(line, &ans); err != nil {
		return protocol.Answer{}, fmt.Errorf("bad answer: %w", err)
	}
	return ans, nil
}
