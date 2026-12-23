package engine_test

// The tests in this file check that a task keeps the open blocked report of its worker or reviewer, and the reason that it escalated.
// A later report or verdict of the same agent clears the block, and so does an answer by the lead.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

// saveAndRender saves tk and then archives a done t2.
// The archive rewrites status.md and status.json, which a save through the store alone does not.
func (v env) saveAndRender(t *testing.T, tk task.Task) {
	t.Helper()
	err := v.st.Save(tk)
	if err != nil {
		t.Fatal(err)
	}
	v.create(t, 2, 1, task.Done)
	mustOK(t, v.run("lead", "", "task archive", "", "t2"))
}

// earlierReviewerBlock brings t1 to the review of round 2 and saves a block of the reviewer of round 1.
func (v env) earlierReviewerBlock(t *testing.T) {
	t.Helper()
	v.reviewing(t)
	tk := v.state(t, "t1")
	tk.Blocked = task.Block{Agent: "review-t1-1", Text: "Which branch?", Since: v.clock.now}
	v.saveAndRender(t, tk)
}

// blockedBy returns a setup that runs setup and then lets agent report that t1 is blocked.
func blockedBy(setup func(*env, *testing.T), agent string) func(*env, *testing.T) {
	return func(v *env, t *testing.T) {
		t.Helper()
		setup(v, t)
		mustOK(t, v.run(agent, "t1", "report blocked", "Which branch?"))
	}
}

// answeredBlock leaves t1 with a block of its worker that the lead answered.
func (v env) answeredBlock(t *testing.T) {
	t.Helper()
	blockedBy((*env).working, "worker-t1")(&v, t)
	mustOK(t, v.run("lead", "", "send", "Use main.", "worker-t1"))
}

// slotWaitBlock leaves t1 with a block of its worker and a slot wait.
func (v env) slotWaitBlock(t *testing.T) {
	t.Helper()
	blockedBy((*env).working, "worker-t1")(&v, t)
	tk := v.state(t, "t1")
	tk.SlotWait = v.clock.now
	v.saveAndRender(t, tk)
}

// checkRuns gives the working t1 a check and lets its worker report done, so the check runs.
func (v *env) checkRuns(t *testing.T) {
	t.Helper()
	v.seedChecked(t, task.Working, 0)
	mustOK(t, v.run("worker-t1", "t1", "report done", "All done."))
}

func TestTheTaskViewsShowAnOpenBlock(t *testing.T) {
	since := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC).In(time.Local).Format("2006-01-02 15:04")
	tests := []struct {
		name  string
		setup func(*env, *testing.T)
		label string
		// shown is the block as task show prints it. It is empty when no block counts.
		shown string
	}{
		{"a worker's block", blockedBy((*env).working, "worker-t1"), "working (blocked since " + since + ")",
			"Blocked: worker-t1 asked 47 minutes ago\nQuestion: Which branch?\n"},
		{"a reviewer's block", blockedBy((*env).firstReview, "review-t1-1"), "review (blocked since " + since + ")",
			"Blocked: review-t1-1 asked 47 minutes ago\nQuestion: Which branch?\n"},
		{"a slot wait beats a block", (*env).slotWaitBlock, "working (waits for a slot)",
			"Blocked: worker-t1 asked 47 minutes ago\nQuestion: Which branch?\n"},
		{"a running check beats a block", blockedBy((*env).checkRuns, "worker-t1"), "working (check runs)",
			"Blocked: worker-t1 asked 47 minutes ago\nQuestion: Which branch?\n"},
		{"the block of an earlier reviewer", (*env).earlierReviewerBlock, "review", ""},
		{"an answered block", (*env).answeredBlock, "working", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newEnv(t)
			tt.setup(&v, t)
			v.clock.now = v.clock.now.Add(47 * time.Minute)

			list := v.run("lead", "", "task list", "")
			mustOK(t, list)
			show := v.run("lead", "", "task show", "", "t1")
			mustOK(t, show)
			listJSON := v.listJSON()
			mustOK(t, listJSON)
			statusJSON, err := os.ReadFile(filepath.Join(v.home, "status.json"))
			if err != nil {
				t.Fatal(err)
			}

			line := "t1\t" + tt.label + "\tTitle"
			lines := strings.Split(list.Text, "\n")
			listed := slices.Contains(lines, line)
			if !listed {
				t.Errorf("task list has no line %q:\n%s", line, list.Text)
			}
			v.statusShows(t, "t1", tt.label)
			printed := strings.Contains(show.Text, tt.shown)
			blocked := strings.Contains(show.Text, "Blocked: ")
			if !printed || blocked != (tt.shown != "") {
				t.Errorf("task show does not print the block %q:\n%s", tt.shown, show.Text)
			}
			for name, data := range map[string][]byte{"task list --json": []byte(listJSON.Text), "status.json": statusJSON} {
				var file listFile
				err = json.Unmarshal(data, &file)
				if err != nil {
					t.Fatalf("%s: %s", name, err)
				}
				i := slices.IndexFunc(file.Tasks, func(tk listedTask) bool { return tk.ID == "t1" })
				if i < 0 || file.Tasks[i].Label != tt.label {
					t.Errorf("%s does not label t1 %q:\n%s", name, tt.label, data)
				}
			}
		})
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
