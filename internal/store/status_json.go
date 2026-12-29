package store

import (
	"bytes"
	"path/filepath"
	"strings"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

// statusVersion is the version of the status.json format. A change to a field's meaning or type needs a new version.
const statusVersion = 1

// The limits of the texts in status.json, in runes, keep the file small when an agent writes a long report.
const (
	waitTextLimit = 1000
	noteLimit     = 300
	pushedLimit   = 2000
)

// StatusTask is one task in status.json.
type StatusTask struct {
	ID, State string
	// Title is the shown title, as plain text.
	Title string
	// Label is the state column of status.md.
	Label string
	Round int
	// Agents holds the session names of the task, and is empty when no session belongs to it.
	Agents []string
	// Updated is zero for a task that never changed.
	Updated time.Time
	// QueuedAt is the task's field of the same name.
	QueuedAt time.Time
	Wait     StatusWait
	// Note and Pushed are the worker's latest report and latest push report, and are empty until the worker sends one.
	Note, Pushed string
}

// UpdatedText returns Updated in UTC as RFC 3339, or "" for a task that never changed.
func (t StatusTask) UpdatedText() string { return utcText(t.Updated) }

// QueuedAtText returns QueuedAt in the form of UpdatedText, or "" when the task has no queue time.
func (t StatusTask) QueuedAtText() string { return utcText(t.QueuedAt) }

func utcText(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(time.RFC3339)
}

// StatusWait says why a task does not move on. Kind is empty when the task does not wait.
type StatusWait struct {
	Kind string
	// Text is the blocked question or the escalation reason, and is empty for any other kind.
	Text string
	// Tasks holds the ids that a task of kind "after" waits on, and is empty for any other kind.
	Tasks []string
}

type statusFile struct {
	Version int              `json:"version"`
	Tasks   []statusTaskFile `json:"tasks"`
}

type statusTaskFile struct {
	ID       string         `json:"id"`
	Title    string         `json:"title"`
	State    string         `json:"state"`
	Label    string         `json:"label"`
	Round    int            `json:"round"`
	Agents   []string       `json:"agents"`
	Updated  string         `json:"updated"`
	QueuedAt string         `json:"queued_at,omitempty"`
	Wait     statusWaitFile `json:"wait"`
	Note     string         `json:"note"`
	Pushed   string         `json:"pushed"`
}

type statusWaitFile struct {
	Kind  string   `json:"kind"`
	Text  string   `json:"text"`
	Tasks []string `json:"tasks"`
}

// RenderStatusJSON returns the text of status.json with the tasks in the given order.
// It cuts long texts, puts the note on one line, and writes every list as an array.
func RenderStatusJSON(tasks []StatusTask) ([]byte, error) {
	file := statusFile{Version: statusVersion, Tasks: []statusTaskFile{}}
	for _, t := range tasks {
		file.Tasks = append(file.Tasks, statusTaskFile{
			ID: t.ID, Title: t.Title, State: t.State, Label: t.Label, Round: t.Round,
			Agents: orEmpty(t.Agents), Updated: t.UpdatedText(), QueuedAt: t.QueuedAtText(),
			Wait:   statusWaitFile{Kind: t.Wait.Kind, Text: cut(t.Wait.Text, waitTextLimit), Tasks: orEmpty(t.Wait.Tasks)},
			Note:   cut(strings.Join(strings.Fields(t.Note), " "), noteLimit),
			Pushed: cut(t.Pushed, pushedLimit),
		})
	}
	var b bytes.Buffer
	if err := protocol.WriteJSON(&b, file); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// orEmpty returns list, or an empty list for nil, so the JSON holds an array and never null.
func orEmpty(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

// cut returns s when it has at most limit runes. A longer s keeps its first runes and ends in "...", limit runes in all.
func cut(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return string(runes[:limit-3]) + "..."
}

func (f files) WriteStatusJSON(data []byte) error {
	return writeFile(filepath.Join(f.dir, "status.json"), data)
}
