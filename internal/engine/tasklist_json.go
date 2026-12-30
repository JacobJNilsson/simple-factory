package engine

import (
	"strings"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// taskListVersion is the version of the sfy task list --json document. A change to a field's meaning or type needs a new version.
const taskListVersion = 1

// taskFacts is one task in the sfy task list --json document.
// The fields from id to queued_at mean what they mean in status.json.
// Repo and Push are the texts of the task file's sections, and Branch is empty until sfy picks a branch. Each is empty when there is none.
type taskFacts struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	State    string   `json:"state"`
	Label    string   `json:"label"`
	Round    int      `json:"round"`
	Agents   []string `json:"agents"`
	Updated  string   `json:"updated"`
	QueuedAt string   `json:"queued_at,omitempty"`
	Archived bool     `json:"archived"`
	Repo     string   `json:"repo"`
	Branch   string   `json:"branch"`
	Push     string   `json:"push"`
	// Claim is the ref of a claimed task, and the key is absent otherwise.
	Claim string `json:"claim,omitempty"`
	// List is the list that the task starts in, and the key is absent for build.
	List string `json:"list,omitempty"`
}

type taskListFile struct {
	Version int         `json:"version"`
	Tasks   []taskFacts `json:"tasks"`
}

// factsOfTask returns the facts of t. It reads no git state, so a list stays cheap.
func (e *Engine) factsOfTask(t task.Task, all []task.Task) taskFacts {
	s := e.statusTask(t, all)
	return taskFacts{
		ID: s.ID, Title: s.Title, State: s.State, Label: s.Label, Round: s.Round, Agents: s.Agents, Updated: s.UpdatedText(), QueuedAt: s.QueuedAtText(),
		Archived: t.Archived, Repo: t.Repo, Branch: e.w.BranchOf(t), Push: string(t.Push), Claim: t.Claim.Ref, List: e.otherList(t),
	}
}

// taskListJSON renders the tasks of all that are archived or not, in the order of the text list.
func (e *Engine) taskListJSON(all []task.Task, archived bool) (string, error) {
	file := taskListFile{Version: taskListVersion, Tasks: []taskFacts{}}
	for _, t := range all {
		if t.Archived == archived {
			file.Tasks = append(file.Tasks, e.factsOfTask(t, all))
		}
	}
	var b strings.Builder
	if err := protocol.WriteJSON(&b, file); err != nil {
		return "", err
	}
	return b.String(), nil
}
