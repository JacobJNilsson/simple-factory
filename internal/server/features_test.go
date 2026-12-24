package server_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/server"
	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// startHeldServer starts a server whose first tick starts a queued task's worker and holds the engine until the test ends.
func startHeldServer(t *testing.T) (socket string) {
	t.Helper()
	st := store.Files(t.TempDir())
	l := heldLauncher{launcher: &launcher{}, entered: make(chan struct{}), release: make(chan struct{})}
	eng := engine.New(st, l, nil, workspaces{}, config.Config{ReviewRounds: 3, MaxWorkers: 2, ResendMinutes: 5}, clock{})
	if err := st.Create(task.Task{ID: "t1", Title: "Title", Description: "Do it.", Goal: "Done.", State: task.Queued, Source: "lead"}); err != nil {
		t.Fatal(err)
	}
	socket = newSocket(t)
	start(t, socket, eng, 10*time.Millisecond, io.Discard)
	<-l.entered
	// The cleanups run last first, so the start returns before the server stops.
	t.Cleanup(func() { close(l.release) })
	return socket
}

func TestFeaturesAnswersWhileAnotherRequestHoldsTheEngine(t *testing.T) {
	socket := startHeldServer(t)

	build, err := server.AskBuild(socket, 2*time.Second)

	if err != nil {
		t.Fatal(err)
	}
	want := protocol.Build{Release: "9.9.9", Features: protocol.Features()}
	if !reflect.DeepEqual(build, want) {
		t.Errorf("AskBuild = %+v, want %+v", build, want)
	}
}

func TestAHookReportAnswersWithinASecondWhileATickWaitsForTheMultiplexer(t *testing.T) {
	socket := startHeldServer(t)

	a, err := server.CallWithin(socket, protocol.Request{Caller: protocol.Caller{Agent: "lead"}, Command: "hook busy"}, time.Second)

	if err != nil {
		t.Fatal(err)
	}
	if !a.OK {
		t.Errorf("hook busy answered %+v", a)
	}
}

func TestAskBuildGivesAnEmptyBuildForAProcessThatDoesNotKnowTheRequest(t *testing.T) {
	socket := filepath.Join(shortDir(t), "old.sock")
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		// Read the whole request first so the client's write cannot hit a closed socket.
		_, _ = bufio.NewReader(conn).ReadBytes('\n')
		_ = json.NewEncoder(conn).Encode(protocol.Answer{Error: `unknown command "features"`})
	}()

	build, err := server.AskBuild(socket, 2*time.Second)

	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(build, protocol.Build{}) {
		t.Errorf("AskBuild = %+v, want an empty Build", build)
	}
}
