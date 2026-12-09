package server_test

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/server"
	"github.com/JacobJNilsson/simple-factory/internal/session"
	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// Listens tells a running factory from a stopped one without a request, so a busy engine still counts as running.

// heldLauncher holds each session start open until release closes. It closes entered when the first start begins.
type heldLauncher struct {
	*launcher
	entered, release chan struct{}
}

func (l heldLauncher) Start(s session.Spec) error {
	close(l.entered)
	<-l.release
	return l.launcher.Start(s)
}

func TestListensIsTrueWhileTheEngineHandlesASlowStart(t *testing.T) {
	st := store.Files(t.TempDir())
	l := heldLauncher{launcher: &launcher{}, entered: make(chan struct{}), release: make(chan struct{})}
	eng := engine.New(st, l, nil, workspaces{}, config.Config{ReviewRounds: 3, MaxWorkers: 2, ResendMinutes: 5}, clock{})
	if err := st.Create(task.Task{ID: "t1", Title: "Title", Description: "Do it.", Goal: "Done.", State: task.Queued, Source: "lead"}); err != nil {
		t.Fatal(err)
	}
	socket := newSocket(t)
	start(t, socket, eng, 10*time.Millisecond, io.Discard)
	<-l.entered
	defer close(l.release)

	if !server.Listens(socket) {
		t.Error("Listens = false for a server whose engine is busy")
	}
}

func TestListensIsFalseWithoutAServer(t *testing.T) {
	stale := newSocket(t)
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "unix", stale)
	if err != nil {
		t.Fatal(err)
	}
	unix, ok := ln.(*net.UnixListener)
	if !ok {
		t.Fatal("not a unix listener")
	}
	unix.SetUnlinkOnClose(false)
	_ = ln.Close()

	for name, socket := range map[string]string{"a missing socket": newSocket(t), "a stale socket file": stale} {
		if server.Listens(socket) {
			t.Errorf("Listens = true for %s", name)
		}
	}
}
