package engine

import (
	"strings"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// taskShowVersion is the version of the sfy task show --json document. A change to a field's meaning or type needs a new version.
const taskShowVersion = 1

// taskResult is one verdict or one piece of feedback in the sfy task show --json document.
// Kind is "verdict" or "feedback", and Pass is false for feedback.
type taskResult struct {
	Kind  string `json:"kind"`
	Round int    `json:"round"`
	Pass  bool   `json:"pass"`
	Text  string `json:"text"`
}

// blockedFacts is the open blocked report of a task, with the whole question.
type blockedFacts struct {
	Agent    string `json:"agent"`
	Question string `json:"question"`
}

// taskShowTask is the task of the sfy task show --json document. Blocked is nil when no blocked report is open.
type taskShowTask struct {
	taskFacts
	Blocked *blockedFacts `json:"blocked,omitempty"`
}

type taskShowFile struct {
	Version  int          `json:"version"`
	Task     taskShowTask `json:"task"`
	Markdown string       `json:"markdown"`
	Results  []taskResult `json:"results"`
}

// taskShowJSON renders t with its task file and its verdicts, in the order that the text output uses.
func (e *Engine) taskShowJSON(t task.Task, all []task.Task, verdicts []store.Verdict) (string, error) {
	file := taskShowFile{Version: taskShowVersion, Task: taskShowTask{taskFacts: e.factsOfTask(t, all)}, Markdown: t.Markdown(), Results: []taskResult{}}
	if b, ok := e.openBlock(t); ok {
		file.Task.Blocked = &blockedFacts{Agent: b.Agent, Question: b.Text}
	}
	for _, v := range verdicts {
		r := taskResult{Kind: "verdict", Round: v.Round, Pass: v.Pass, Text: v.Body}
		if v.Feedback {
			r.Kind = "feedback"
		}
		file.Results = append(file.Results, r)
	}
	var b strings.Builder
	if err := protocol.WriteJSON(&b, file); err != nil {
		return "", err
	}
	return b.String(), nil
}
