package store_test

// The tests in this file check status.json, the task status that programs read.
// It lists the tasks in the order of status.md, keeps the title as plain text, and always writes arrays and UTC times.

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

func TestRenderStatusJSONMatchesTheGoldenFile(t *testing.T) {
	cet := time.FixedZone("CET", 3600)
	tasks := []store.StatusTask{
		{
			ID: "t2", Title: "Fix a | b", State: "review", Label: "review", Round: 2,
			Agents: []string{"worker-t2", "review-t2-2"}, Updated: time.Date(2026, 11, 29, 11, 15, 0, 0, cet),
			Wait: store.StatusWait{Kind: "blocked", Text: "Which branch?\nmain or dev?"},
			Note: "The tests pass.\nThe docs are done.", Pushed: "Opened https://github.com/example/project/pull/12",
		},
		{
			ID: "t1", Title: "Example", State: "queued", Label: "queued (after t5)", QueuedAt: time.Date(2026, 11, 29, 9, 30, 0, 0, cet),
			Wait: store.StatusWait{Kind: "after", Tasks: []string{"t5"}},
		},
	}

	got, err := store.RenderStatusJSON(tasks)

	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("testdata", "status.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderStatusJSONWritesAnEmptyTaskListAsAnArray(t *testing.T) {
	got, err := store.RenderStatusJSON(nil)

	if err != nil {
		t.Fatal(err)
	}
	if want := "{\n  \"version\": 1,\n  \"tasks\": []\n}\n"; string(got) != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestRenderStatusJSONCutsLongTexts(t *testing.T) {
	tests := []struct {
		name string
		in   store.StatusTask
		// field reads the text that the test is about from the decoded task.
		field func(statusTask) string
		want  string
	}{
		{"a question up to 1000 runes stays whole", store.StatusTask{Wait: store.StatusWait{Text: strings.Repeat("ä", 1000)}},
			func(s statusTask) string { return s.Wait.Text }, strings.Repeat("ä", 1000)},
		{"a longer question ends in dots", store.StatusTask{Wait: store.StatusWait{Text: strings.Repeat("ä", 1001)}},
			func(s statusTask) string { return s.Wait.Text }, strings.Repeat("ä", 997) + "..."},
		{"a longer note ends in dots", store.StatusTask{Note: strings.Repeat("n", 301)},
			func(s statusTask) string { return s.Note }, strings.Repeat("n", 297) + "..."},
		{"a longer push report ends in dots", store.StatusTask{Pushed: strings.Repeat("p", 2001)},
			func(s statusTask) string { return s.Pushed }, strings.Repeat("p", 1997) + "..."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := store.RenderStatusJSON([]store.StatusTask{tt.in})
			if err != nil {
				t.Fatal(err)
			}

			var got statusFile
			if err := json.Unmarshal(data, &got); err != nil {
				t.Fatal(err)
			}
			if text := tt.field(got.Tasks[0]); text != tt.want {
				t.Fatalf("got %d runes %q, want %d runes", len([]rune(text)), text, len([]rune(tt.want)))
			}
		})
	}
}

// statusFile and statusTask decode status.json as a reader does.
type statusFile struct {
	Tasks []statusTask `json:"tasks"`
}

type statusTask struct {
	Wait struct {
		Text string `json:"text"`
	} `json:"wait"`
	Note   string `json:"note"`
	Pushed string `json:"pushed"`
}

func TestStatusOrderListsUnarchivedTasksInTableOrder(t *testing.T) {
	escalated := sample("t1", task.Escalated)
	newer := sample("t2", task.Queued)
	newer.Updated = noon.Add(time.Hour)
	older := sample("t3", task.Queued)
	older.Updated = noon
	archived := sample("t4", task.Done)
	archived.Archived = true
	never := sample("t5", task.New)
	never.Updated = time.Time{}

	got := store.StatusOrder([]task.Task{never, older, archived, newer, escalated})

	var ids []string
	for _, tk := range got {
		ids = append(ids, tk.ID)
	}
	if want := []string{"t1", "t2", "t3", "t5"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("got %v, want %v", ids, want)
	}
}

func TestAgentsNamesTheSessionsOfATask(t *testing.T) {
	pushing := sample("t1", task.Review)
	pushing.Pushing = true
	reviewed := sample("t1", task.Review)
	reviewed.Round = 2
	reviewed.Model = "big"
	tests := []struct {
		name string
		in   task.Task
		want []string
	}{
		{"a working task", sample("t1", task.Working), []string{"worker-t1"}},
		{"a task in review", reviewed, []string{"worker-t1", "review-t1-2"}},
		{"a task that waits for a push", pushing, []string{"worker-t1"}},
		{"a queued task", sample("t1", task.Queued), []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := store.Agents(tt.in); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestWriteStatusJSONLeavesOnlyTheStatusFile(t *testing.T) {
	dir := t.TempDir()
	s := store.Files(dir)

	if err := s.WriteStatusJSON([]byte("{}\n")); err != nil {
		t.Fatal(err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "status.json" {
		t.Fatalf("got %v, want only status.json", entries)
	}
	body, _ := os.ReadFile(filepath.Join(dir, "status.json"))
	if string(body) != "{}\n" {
		t.Fatalf("got %q", body)
	}
}
