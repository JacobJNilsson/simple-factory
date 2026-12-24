// Package hookqueue holds the hook reports that wait for the engine, in the order they arrived.
package hookqueue

import (
	"errors"
	"slices"
	"sync"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

// ErrFull is the error of Push when the queue holds as many reports as it may.
var ErrFull = errors.New("too many hook reports wait for sfy")

// Event is one waiting hook report.
type Event struct {
	// Seq is the place of the report in the order of all pushes. It starts at 1 and grows by 1 with each push.
	Seq uint64
	Req protocol.Request
}

// Queue holds waiting hook reports. Its methods are safe for concurrent use.
type Queue struct {
	mu      sync.Mutex
	limit   int
	lastSeq uint64
	events  []Event
}

// New returns an empty queue that holds at most limit reports.
func New(limit int) *Queue {
	return &Queue{limit: limit}
}

// Push adds req as the newest report and returns its Seq. It fails with ErrFull when the queue is full.
func (q *Queue) Push(req protocol.Request) (uint64, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.events) >= q.limit {
		return 0, ErrFull
	}
	q.lastSeq++
	q.events = append(q.events, Event{Seq: q.lastSeq, Req: req})
	return q.lastSeq, nil
}

// Mark returns the Seq that the next report gets, so every report pushed before this call has a lower Seq.
func (q *Queue) Mark() uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.lastSeq + 1
}

// Cut removes the waiting reports of agent that have a Seq below before, and returns how many it removed.
func (q *Queue) Cut(agent string, before uint64) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	waiting := len(q.events)
	q.events = slices.DeleteFunc(q.events, func(e Event) bool {
		return e.Req.Caller.Agent == agent && e.Seq < before
	})
	return waiting - len(q.events)
}

// Take removes every waiting report and returns them, oldest first.
func (q *Queue) Take() []Event {
	q.mu.Lock()
	defer q.mu.Unlock()
	events := q.events
	q.events = nil
	return events
}

// Len returns how many reports wait.
func (q *Queue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.events)
}
