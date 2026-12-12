package engine_test

// The tests in this file check sfy task list --json, the task facts that programs read.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// listJSON runs sfy task list --json for the lead, with the given flags before it.
func (v env) listJSON(flags ...string) protocol.Answer {
	return v.e.Handle(protocol.Request{Caller: protocol.Caller{Agent: "lead"}, Command: "task list", Args: flags, JSON: true})
}

// listedTask holds the fields that status.json and the task list share.
type listedTask struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	State   string   `json:"state"`
	Label   string   `json:"label"`
	Round   int      `json:"round"`
	Agents  []string `json:"agents"`
	Updated string   `json:"updated"`
}

// listFile is the part of a task list document and of status.json that the tests compare.
type listFile struct {
	Tasks []listedTask `json:"tasks"`
}

// withListedTasks seeds a working task, a task that waits on it, a held task with a repo and a branch, and an unarchived done task.
// It then archives the done task, which also writes status.json.
func withListedTasks(t *testing.T) env {
	t.Helper()
	v := newEnv(t)
	at := func(hour int) time.Time { return time.Date(2026, 12, 12, hour, 0, 0, 0, time.UTC) }
	for _, tk := range []task.Task{
		{ID: "t1", Title: "Disk full", Description: "Do it.", Goal: "Done.", State: task.Working, Round: 1, Source: "drop:alerts", Dir: "/work/t1", Updated: at(9)},
		{ID: "t2", Title: "Rotate logs", Description: "Do it.", Goal: "Done.", State: task.Queued, After: []string{"t1"}, Source: "lead", Updated: at(8)},
		{ID: "t3", Title: "Add a limit", Description: "Do it.", Goal: "Done.", State: task.Held, Round: 1, Source: "lead", Dir: "/work/t3", Updated: at(7),
			Repo: "https://github.com/example/app", Push: task.PushHold, Branch: "feat/add-a-limit"},
		{ID: "t4", Title: "Old work", Description: "Do it.", Goal: "Done.", State: task.Done, Source: "lead", Updated: at(6)},
	} {
		if err := v.st.Create(tk); err != nil {
			t.Fatal(err)
		}
	}
	mustOK(t, v.run("lead", "", "task archive", "", "t4"))
	return v
}

func TestTaskListJSONMatchesTheGoldenFile(t *testing.T) {
	v := withListedTasks(t)

	a := v.listJSON()

	mustOK(t, a)
	if !a.JSON {
		t.Fatal("the answer is not marked as JSON")
	}
	want, err := os.ReadFile(filepath.Join("testdata", "task_list.json"))
	if err != nil {
		t.Fatal(err)
	}
	if a.Text != string(want) {
		t.Fatalf("got:\n%s\nwant:\n%s", a.Text, want)
	}
}

func TestTaskListJSONWithArchivedListsOnlyArchivedTasks(t *testing.T) {
	v := withListedTasks(t)

	a := v.listJSON("--archived")

	mustOK(t, a)
	var got listFile
	if err := json.Unmarshal([]byte(a.Text), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Tasks) != 1 || got.Tasks[0].ID != "t4" {
		t.Fatalf("got %+v, want only t4", got.Tasks)
	}
}

func TestTaskListJSONWithNoTasksHoldsAnEmptyList(t *testing.T) {
	v := newEnv(t)

	a := v.listJSON()

	mustOK(t, a)
	want := "{\n  \"version\": 1,\n  \"tasks\": []\n}\n"
	if a.Text != want {
		t.Fatalf("got %q, want %q", a.Text, want)
	}
}

func TestTaskListJSONSharesItsFieldsWithStatusJSON(t *testing.T) {
	v := withListedTasks(t)

	a := v.listJSON()

	mustOK(t, a)
	var list listFile
	if err := json.Unmarshal([]byte(a.Text), &list); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(v.home, "status.json"))
	if err != nil {
		t.Fatal(err)
	}
	var status listFile
	if err := json.Unmarshal(data, &status); err != nil {
		t.Fatal(err)
	}
	// status.json orders tasks by their last change and the list orders them by id.
	byID := func(a, b listedTask) int { return strings.Compare(a.ID, b.ID) }
	slices.SortFunc(list.Tasks, byID)
	slices.SortFunc(status.Tasks, byID)
	if !reflect.DeepEqual(list.Tasks, status.Tasks) {
		t.Fatalf("list %+v, status.json %+v", list.Tasks, status.Tasks)
	}
}
