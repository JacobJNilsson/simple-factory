package engine_test

// The tests in this file check the wait that status.json gives each task, which says why the task does not move on.
// The first rule that matches wins: escalated, blocked by a running agent, held, after other tasks, a full slot, a push, and a review.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// statusWait decodes the wait of a task in status.json.
type statusWait struct {
	Kind  string   `json:"kind"`
	Text  string   `json:"text"`
	Tasks []string `json:"tasks"`
}

// wait reads status.json and returns the wait of the task with the given id.
func (v env) wait(t *testing.T, id string) statusWait {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(v.home, "status.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Tasks []struct {
			ID   string     `json:"id"`
			Wait statusWait `json:"wait"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	for _, tk := range file.Tasks {
		if tk.ID == id {
			return tk.Wait
		}
	}
	t.Fatalf("status.json does not list %s:\n%s", id, data)
	return statusWait{}
}

func TestStatusJSONGivesTheFirstWaitThatMatches(t *testing.T) {
	tests := []struct {
		name   string
		state  task.State
		round  int
		block  string
		reason string
		after  []string
		// pushing marks a task in review whose review passed.
		pushing bool
		// slotWait marks a task that waits for a slot to go on.
		slotWait bool
		// working is the number of other tasks that work, out of max_workers 2.
		working int
		want    statusWait
	}{
		{"an escalation beats a block", task.Escalated, 1, "worker-t5", "Stuck.", nil, false, false, 0,
			statusWait{Kind: "escalated", Text: "Stuck.", Tasks: []string{}}},
		{"a running worker's block", task.Working, 1, "worker-t5", "", nil, false, false, 0,
			statusWait{Kind: "blocked", Text: "Which branch?", Tasks: []string{}}},
		{"a running reviewer's block beats the review", task.Review, 1, "review-t5-1", "", nil, false, false, 0,
			statusWait{Kind: "blocked", Text: "Which branch?", Tasks: []string{}}},
		{"the block of an earlier reviewer leaves the review", task.Review, 2, "review-t5-1", "", nil, false, false, 0,
			statusWait{Kind: "review", Tasks: []string{}}},
		{"a held task", task.Held, 1, "", "", nil, false, false, 0,
			statusWait{Kind: "held", Tasks: []string{}}},
		{"other tasks beat a full slot", task.Queued, 0, "", "", []string{"t9"}, false, false, 2,
			statusWait{Kind: "after", Tasks: []string{"t9"}}},
		{"a full slot", task.Queued, 0, "", "", nil, false, false, 2,
			statusWait{Kind: "slot", Tasks: []string{}}},
		{"a free slot", task.Queued, 0, "", "", nil, false, false, 1,
			statusWait{Tasks: []string{}}},
		{"a passed review waits for the push", task.Review, 1, "", "", nil, true, false, 0,
			statusWait{Kind: "push", Tasks: []string{}}},
		{"a working task", task.Working, 1, "", "", nil, false, false, 0,
			statusWait{Tasks: []string{}}},
		{"a slot wait beats a block", task.Feedback, 1, "worker-t5", "", nil, false, true, 0,
			statusWait{Kind: "slot", Tasks: []string{}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newEnv(t)
			v.create(t, 6, tt.working, task.Working)
			tk := task.Task{ID: "t5", Title: "Title", Description: "Do it.", Goal: "Done.", Source: "lead",
				State: tt.state, Round: tt.round, Reason: tt.reason, After: tt.after, Pushing: tt.pushing, Dir: "/work/t5"}
			if tt.slotWait {
				tk.SlotWait = v.clock.now
			}
			if tt.block != "" {
				tk.Blocked = task.Block{Agent: tt.block, Text: "Which branch?", Since: v.clock.now}
			}
			if err := v.st.Create(tk); err != nil {
				t.Fatal(err)
			}

			mustOK(t, v.run("lead", "", "task new", taskFile))

			if got := v.wait(t, "t5"); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestStatusJSONFollowsATaskThroughItsWaits(t *testing.T) {
	v := newEnv(t)
	v.working(t)
	none := statusWait{Tasks: []string{}}

	mustOK(t, v.run("worker-t1", "t1", "report blocked", "Which branch?"))
	if got := v.wait(t, "t1"); !reflect.DeepEqual(got, statusWait{Kind: "blocked", Text: "Which branch?", Tasks: []string{}}) {
		t.Fatalf("after the block: %+v", got)
	}

	mustOK(t, v.run("lead", "", "send", "Use main.", "worker-t1"))
	if got := v.wait(t, "t1"); !reflect.DeepEqual(got, none) {
		t.Fatalf("after the answer: %+v", got)
	}

	v.queue(t, 2)
	v.tick(t)
	if got := v.wait(t, "t3"); !reflect.DeepEqual(got, statusWait{Kind: "slot", Tasks: []string{}}) {
		t.Fatalf("with a full slot: %+v", got)
	}

	mustOK(t, v.run("lead", "", "task cancel", "", "t2"))
	if got := v.wait(t, "t3"); !reflect.DeepEqual(got, none) {
		t.Fatalf("with a free slot: %+v", got)
	}

	mustOK(t, v.run("lead", "", "escalate", "", "t1", "stuck"))
	if got := v.wait(t, "t1"); !reflect.DeepEqual(got, statusWait{Kind: "escalated", Text: "stuck", Tasks: []string{}}) {
		t.Fatalf("after the escalation: %+v", got)
	}
}

func TestStatusJSONGivesNoWaitWhileAShellAgentRunsInReview(t *testing.T) {
	v := newEnv(t)
	fc := v.ingest(t)
	v.loadAndAudit(t, fc)

	if tk := v.state(t, "t1"); tk.State != task.Review {
		t.Fatalf("got %s while the route agent runs, want review", tk.State)
	}
	if got := v.wait(t, "t1"); !reflect.DeepEqual(got, statusWait{Tasks: []string{}}) {
		t.Fatalf("got %+v, want no wait", got)
	}
}

// failingJSON is a store whose status.json write always fails.
type failingJSON struct{ store.Store }

func (failingJSON) WriteStatusJSON([]byte) error { return errors.New("disk full") }

func TestAFailedStatusJSONWriteStillWritesStatusMarkdown(t *testing.T) {
	v := newEnv(t)
	v.st = failingJSON{v.st}
	v.e = engine.New(v.st, v.l, v.ch, v.ws, config.Config{ReviewRounds: 3, MaxWorkers: 2}, v.clock)

	ans := v.run("lead", "", "task new", taskFile)

	if ans.OK {
		t.Fatal("task new hid the failed write")
	}
	v.statusShows(t, "t1", "queued")
}
