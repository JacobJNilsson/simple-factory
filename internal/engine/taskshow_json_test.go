package engine_test

// The tests in this file check sfy task show --json, the task and its results that programs read.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

// showJSON runs sfy task show --json for the lead.
func (v env) showJSON(id string) protocol.Answer {
	return v.e.Handle(protocol.Request{Caller: protocol.Caller{Agent: "lead"}, Command: "task show", Args: []string{id}, JSON: true})
}

// withResults gives t3 a failed verdict, feedback and a passed verdict, and returns the environment.
func withResults(t *testing.T) env {
	t.Helper()
	v := withListedTasks(t)
	for _, add := range []func() error{
		func() error { return v.st.AddVerdict("t3", 1, false, "Add a test.") },
		func() error { return v.st.AddFeedback("t3", 1, "Keep it small.") },
		func() error { return v.st.AddVerdict("t3", 2, true, "Looks right.") },
	} {
		if err := add(); err != nil {
			t.Fatal(err)
		}
	}
	return v
}

func TestTaskShowJSONMatchesTheGoldenFile(t *testing.T) {
	v := withResults(t)

	a := v.showJSON("t3")

	mustOK(t, a)
	if !a.JSON {
		t.Fatal("the answer is not marked as JSON")
	}
	want, err := os.ReadFile(filepath.Join("testdata", "task_show.json"))
	if err != nil {
		t.Fatal(err)
	}
	if a.Text != string(want) {
		t.Fatalf("got:\n%s\nwant:\n%s", a.Text, want)
	}
}

func TestTaskShowJSONTaskEqualsTheTaskOfTheList(t *testing.T) {
	v := withResults(t)

	var show struct {
		Task any `json:"task"`
	}
	a := v.showJSON("t3")
	mustOK(t, a)
	if err := json.Unmarshal([]byte(a.Text), &show); err != nil {
		t.Fatal(err)
	}
	var list struct {
		Tasks []any `json:"tasks"`
	}
	l := v.listJSON()
	mustOK(t, l)
	if err := json.Unmarshal([]byte(l.Text), &list); err != nil {
		t.Fatal(err)
	}

	// The list holds t1, t2 and t3 in id order.
	if !reflect.DeepEqual(show.Task, list.Tasks[2]) {
		t.Fatalf("show %v, list %v", show.Task, list.Tasks[2])
	}
}

func TestTaskShowJSONWithoutResultsHoldsAnEmptyList(t *testing.T) {
	v := withListedTasks(t)

	a := v.showJSON("t1")

	mustOK(t, a)
	var got struct {
		Results []json.RawMessage `json:"results"`
	}
	if err := json.Unmarshal([]byte(a.Text), &got); err != nil {
		t.Fatal(err)
	}
	if got.Results == nil || len(got.Results) != 0 {
		t.Fatalf("results %v in %s, want an empty list", got.Results, a.Text)
	}
}
