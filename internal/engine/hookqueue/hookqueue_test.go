package hookqueue_test

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/engine/hookqueue"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

func TestTakeReturnsTheEventsInPushOrderAndEmptiesTheQueue(t *testing.T) {
	q := hookqueue.New(10)
	for _, command := range []string{"hook busy", "hook tool-done", "hook idle"} {
		_, err := q.Push(protocol.Request{Command: command})
		if err != nil {
			t.Fatalf("Push: %s", err)
		}
	}

	waiting := q.Len()
	first := q.Take()
	second := q.Take()

	if waiting != 3 {
		t.Fatalf("Len = %d, want 3", waiting)
	}

	want := []hookqueue.Event{
		{Seq: 1, Req: protocol.Request{Command: "hook busy"}},
		{Seq: 2, Req: protocol.Request{Command: "hook tool-done"}},
		{Seq: 3, Req: protocol.Request{Command: "hook idle"}},
	}
	if !reflect.DeepEqual(first, want) {
		t.Fatalf("first take = %+v, want %+v", first, want)
	}
	if len(second) != 0 {
		t.Fatalf("second take = %v, want no events", second)
	}
}

func TestCutRemovesOnlyTheAgentsEventsBelowTheMark(t *testing.T) {
	q := hookqueue.New(10)
	push := func(agent string) {
		t.Helper()
		_, err := q.Push(protocol.Request{Caller: protocol.Caller{Agent: agent}})
		if err != nil {
			t.Fatalf("Push: %s", err)
		}
	}
	push("worker-t1")
	push("lead")
	push("worker-t1")
	mark := q.Mark()
	push("worker-t1")

	cut := q.Cut("worker-t1", mark)

	if cut != 2 {
		t.Fatalf("Cut = %d, want 2", cut)
	}
	want := []hookqueue.Event{
		{Seq: 2, Req: protocol.Request{Caller: protocol.Caller{Agent: "lead"}}},
		{Seq: 4, Req: protocol.Request{Caller: protocol.Caller{Agent: "worker-t1"}}},
	}
	got := q.Take()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("kept events = %+v, want %+v", got, want)
	}
}

func TestPushFailsWhileTheQueueIsFull(t *testing.T) {
	q := hookqueue.New(2)
	for range 2 {
		_, err := q.Push(protocol.Request{})
		if err != nil {
			t.Fatalf("Push: %s", err)
		}
	}

	_, err := q.Push(protocol.Request{})
	if !errors.Is(err, hookqueue.ErrFull) {
		t.Fatalf("Push on a full queue: %v, want ErrFull", err)
	}

	q.Take()

	_, err = q.Push(protocol.Request{})
	if err != nil {
		t.Fatalf("Push after Take: %s", err)
	}
}

func TestPushesAtTheSameTimeGetDistinctRisingSeqs(t *testing.T) {
	const pushes = 50
	q := hookqueue.New(pushes)

	var wg sync.WaitGroup
	for range pushes {
		wg.Go(func() {
			_, err := q.Push(protocol.Request{})
			if err != nil {
				t.Errorf("Push: %s", err)
			}
		})
	}
	wg.Wait()

	events := q.Take()
	if len(events) != pushes {
		t.Fatalf("Take returned %d events, want %d", len(events), pushes)
	}
	for i := 1; i < len(events); i++ {
		if events[i].Seq <= events[i-1].Seq {
			t.Fatalf("Seq %d follows Seq %d", events[i].Seq, events[i-1].Seq)
		}
	}
}
