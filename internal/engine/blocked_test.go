package engine_test

// The tests in this file check that a task keeps the open blocked report of its worker or reviewer, and the reason that it escalated.
// A later report or verdict of the same agent clears the block, and so does an answer by the lead.

import (
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// working queues t1 and starts its worker, so worker-t1 may report.
func (v env) working(t *testing.T) {
	t.Helper()
	mustOK(t, v.run("lead", "", "task new", taskFile))
	v.tick(t)
}

// staleBlock starts the review of t1 and saves an hour-old block of its worker, as a session that ended without an answer leaves it.
func (v env) staleBlock(t *testing.T) {
	t.Helper()
	v.firstReview(t)
	tk := v.state(t, "t1")
	tk.Blocked = task.Block{Agent: "worker-t1", Text: "Which tag?", Since: v.clock.now.Add(-time.Hour)}
	if err := v.st.Save(tk); err != nil {
		t.Fatal(err)
	}
}

func TestABlockedReportStaysUntilItsAnswer(t *testing.T) {
	asked := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		// setup brings t1 to a state where agent may report blocked.
		setup func(env, *testing.T)
		agent string
		// then runs after the blocked report. It is nil for a row that runs nothing more.
		then func(env) protocol.Answer
		want task.Block
	}{
		{"a worker's block", env.working, "worker-t1", nil,
			task.Block{Agent: "worker-t1", Text: "Which branch?", Since: asked, Worker: true}},
		{"a reviewer's block", env.firstReview, "review-t1-1", nil,
			task.Block{Agent: "review-t1-1", Text: "Which branch?", Since: asked}},
		{"a repeat replaces the text and keeps the time", env.working, "worker-t1",
			func(v env) protocol.Answer {
				v.clock.now = v.clock.now.Add(time.Minute)
				return v.run("worker-t1", "t1", "report blocked", "Which tag?")
			},
			task.Block{Agent: "worker-t1", Text: "Which tag?", Since: asked, Worker: true}},
		{"a block by another agent starts a new time", env.staleBlock, "review-t1-1", nil,
			task.Block{Agent: "review-t1-1", Text: "Which branch?", Since: asked}},
		{"a later report clears it", env.working, "worker-t1",
			func(v env) protocol.Answer { return v.run("worker-t1", "t1", "report progress", "Going on.") },
			task.Block{}},
		{"a verdict clears it", env.firstReview, "review-t1-1",
			func(v env) protocol.Answer { return v.run("review-t1-1", "t1", "verdict pass", "Looks right.") },
			task.Block{}},
		{"a message from the lead clears it", env.working, "worker-t1",
			func(v env) protocol.Answer { return v.run("lead", "", "send", "Use main.", "worker-t1") },
			task.Block{}},
		{"a message to another agent keeps it", env.firstReview, "review-t1-1",
			func(v env) protocol.Answer { return v.run("lead", "", "send", "Wait.", "worker-t1") },
			task.Block{Agent: "review-t1-1", Text: "Which branch?", Since: asked}},
		{"feedback clears the block of any agent", env.firstReview, "review-t1-1",
			func(v env) protocol.Answer { return v.run("lead", "", "task feedback", "Use main.", "t1") },
			task.Block{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newEnv(t)
			tt.setup(v, t)

			mustOK(t, v.run(tt.agent, "t1", "report blocked", "Which branch?"))
			if tt.then != nil {
				mustOK(t, tt.then(v))
			}

			if got := v.state(t, "t1").Blocked; got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestABlockAndItsAnswerKeepTheTimeOfTheLastChange(t *testing.T) {
	v := newEnv(t)
	v.working(t)
	updated := v.state(t, "t1").Updated

	v.clock.now = v.clock.now.Add(time.Minute)
	mustOK(t, v.run("worker-t1", "t1", "report blocked", "Which branch?"))
	blocked := v.state(t, "t1")
	v.clock.now = v.clock.now.Add(time.Minute)
	mustOK(t, v.run("lead", "", "send", "Use main.", "worker-t1"))
	answered := v.state(t, "t1")

	if blocked.Blocked.Agent != "worker-t1" || !blocked.Updated.Equal(updated) || !answered.Updated.Equal(updated) {
		t.Errorf("blocked %+v at %v and answered at %v, want the time %v", blocked.Blocked, blocked.Updated, answered.Updated, updated)
	}
}

func TestAnEscalationSavesItsReason(t *testing.T) {
	tests := []struct {
		name     string
		state    task.State
		round    int
		escalate func(env) protocol.Answer
		want     string
	}{
		{"by the lead", task.Working, 0,
			func(v env) protocol.Answer { return v.run("lead", "", "escalate", "", "t1", "need", "a", "decision") },
			"need a decision"},
		{"after the last review round", task.Review, 3,
			func(v env) protocol.Answer { return v.run("review-t1-3", "t1", "verdict fail", "Still wrong.") },
			"Task t1 failed review round 3."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newEnv(t)
			v.seed(t, tt.state, tt.round)

			mustOK(t, tt.escalate(v))

			if got := v.state(t, "t1"); got.State != task.Escalated || got.Reason != tt.want {
				t.Errorf("got state %s and reason %q, want escalated and %q", got.State, got.Reason, tt.want)
			}
		})
	}
}
