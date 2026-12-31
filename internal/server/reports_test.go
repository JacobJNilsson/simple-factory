package server_test

// A session's report socket proves who calls: the server takes the name from the socket and never from the request.

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/identity"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/server"
	"github.com/JacobJNilsson/simple-factory/internal/session"
	"github.com/JacobJNilsson/simple-factory/internal/sessiontmp"
	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

type reporting struct {
	eng     *engine.Engine
	store   store.Store
	reports *server.ReportSockets
	home    string
	folders sessiontmp.Folders
}

// startReporting returns an engine that checks session tokens, with the running task t1 and its report sockets.
func startReporting(t *testing.T) reporting {
	t.Helper()
	home := shortDir(t)
	r := reporting{home: home, store: store.Files(home), folders: sessiontmp.Folders{Home: home, Root: filepath.Join(home, "tmp")}}
	cfg := config.Config{ReviewRounds: 3, MaxWorkers: 2, ResendMinutes: 5}
	r.eng = engine.New(r.store, &launcher{}, nil, workspaces{}, cfg, clock{})
	r.reports = server.NewReportSockets(home, io.Discard)
	r.eng.SetTempDirs(r.reports.TempDirs(r.folders))
	r.reports.Start(r.eng)
	t.Cleanup(r.reports.Shutdown)
	lead := protocol.Caller{Agent: protocol.Lead}
	for _, req := range []protocol.Request{{Command: "task new", Body: taskFile}, {Command: "task queue", Args: []string{"t1"}, Caller: lead}} {
		if ans := r.eng.Handle(req); !ans.OK {
			t.Fatalf("%s: %s", req.Command, ans.Error)
		}
	}
	if err := r.eng.Tick(); err != nil {
		t.Fatalf("Tick: %s", err)
	}
	// The engine trusts the name of the setup requests only.
	r.eng.SetAuth(identity.Folder{Home: home})
	return r
}

// listen gives the session of spec a token and a report socket, as a start of the session does.
func (r reporting) listen(t *testing.T, spec session.Spec) string {
	t.Helper()
	if _, err := (identity.Folder{Home: r.home}).Issue(spec.Name); err != nil {
		t.Fatalf("Issue: %s", err)
	}
	dir, err := r.folders.For(spec.Name)
	if err != nil {
		t.Fatalf("For: %s", err)
	}
	socket, err := r.reports.Listen(spec, dir)
	if err != nil {
		t.Fatalf("Listen: %s", err)
	}
	return socket
}

var (
	workerOfT1   = session.Spec{Name: "worker-t1", Kind: "worker", Task: "t1"}
	reviewerOfT1 = session.Spec{Name: "review-t1-1", Kind: "reviewer", Task: "t1"}
)

func TestAReportOnTheSocketCountsForTheSessionOfTheSocket(t *testing.T) {
	r := startReporting(t)
	socket := r.listen(t, workerOfT1)
	forged := protocol.Caller{Agent: "lead", Task: "t9", Token: "forged", Factory: "other"}

	ans, err := server.Call(socket, protocol.Request{Command: "report done", Args: []string{"finished"}, Caller: forged})
	if err != nil {
		t.Fatalf("Call: %s", err)
	}

	got, err := r.store.Task("t1")
	if err != nil {
		t.Fatalf("Task: %s", err)
	}
	if !ans.OK || got.State != task.Review {
		t.Fatalf("answer %+v, state %s, want review", ans, got.State)
	}
	info, err := os.Stat(socket)
	if err != nil {
		t.Fatalf("Stat: %s", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("socket mode %v, want 0600", info.Mode().Perm())
	}
}

func TestASocketTakesOnlyTheCommandsOfItsKind(t *testing.T) {
	r := startReporting(t)
	worker, reviewer := r.listen(t, workerOfT1), r.listen(t, reviewerOfT1)
	tests := []struct {
		socket, command string
		// refused is false for a command that reaches the engine, whatever the engine answers.
		refused bool
	}{
		{worker, "verdict pass", true},
		{worker, "run", true},
		{worker, "task new", true},
		{worker, "task list", true},
		{worker, protocol.FeaturesCommand, true},
		{worker, "inbox", false},
		{reviewer, "report done", true},
		{reviewer, "verdict pass", false},
	}
	for _, tc := range tests {
		t.Run(filepath.Base(tc.socket)+" "+tc.command, func(t *testing.T) {
			ans, err := server.Call(tc.socket, protocol.Request{Command: tc.command, Body: "ok"})
			if err != nil {
				t.Fatalf("Call: %s", err)
			}

			if refused := strings.Contains(ans.Error, "is not for a "); refused != tc.refused {
				t.Fatalf("refused %v, want %v: %+v", refused, tc.refused, ans)
			}
		})
	}
}

// keptFolders leaves each temporary folder in place, so only the report sockets can remove a socket.
type keptFolders struct{ sessiontmp.Folders }

func (keptFolders) SetAside(string) (func() error, error) {
	return func() error { return nil }, nil
}

func TestTheSocketEndsWithItsSession(t *testing.T) {
	r := startReporting(t)
	r.eng.SetTempDirs(r.reports.TempDirs(keptFolders{r.folders}))
	socket := r.listen(t, workerOfT1)
	// A second name of the socket file reaches the listener after the first name is gone.
	link := filepath.Join(r.home, "link")
	if err := os.Link(socket, link); err != nil {
		t.Fatalf("Link: %s", err)
	}

	ans := r.eng.Handle(protocol.Request{Command: "task cancel", Args: []string{"t1"}})

	if !ans.OK {
		t.Fatalf("task cancel: %s", ans.Error)
	}
	if _, err := os.Stat(socket); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Stat: %v, want no socket file", err)
	}
	var notRunning *server.NotRunningError
	if _, err := server.Call(link, protocol.Request{Command: "inbox"}); !errors.As(err, &notRunning) {
		t.Errorf("Call: %v, want a NotRunningError", err)
	}
}

func TestARestartedProcessListensAgainForARunningSession(t *testing.T) {
	r := startReporting(t)
	socket := r.listen(t, workerOfT1)
	r.reports.Shutdown()

	restarted := server.NewReportSockets(r.home, io.Discard)
	restarted.Start(r.eng)
	t.Cleanup(restarted.Shutdown)

	ans, err := server.Call(socket, protocol.Request{Command: "report progress", Args: []string{"half"}})
	if err != nil {
		t.Fatalf("Call: %s", err)
	}
	if !ans.OK {
		t.Fatalf("report progress: %s", ans.Error)
	}
}

func TestATooLongSocketPathIsRefused(t *testing.T) {
	reports := server.NewReportSockets(t.TempDir(), io.Discard)
	dir := filepath.Join(t.TempDir(), strings.Repeat("a", 100))

	_, err := reports.Listen(workerOfT1, dir)

	var tooLong *server.SocketPathError
	if !errors.As(err, &tooLong) || tooLong.Path != filepath.Join(dir, "sfy.sock") {
		t.Fatalf("Listen: %v, want a SocketPathError with the whole path", err)
	}
}
