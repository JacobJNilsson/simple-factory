// Package task defines a task, its states and its file format.
package task

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/JacobJNilsson/simple-factory/internal/drop"
	"github.com/JacobJNilsson/simple-factory/internal/process"
)

// State is a step in a task's life.
type State string

// The task states from the spec.
const (
	New       State = "new"
	Queued    State = "queued"
	Working   State = "working"
	Review    State = "review"
	Feedback  State = "feedback"
	Held      State = "held"
	Approved  State = "approved"
	Done      State = "done"
	Escalated State = "escalated"
	Cancelled State = "cancelled"
)

// Push is the value of a task file's Push section. It says whether and when the worker pushes the task branch.
type Push string

// PushHold makes the push of the branch wait for the operator's release.
const PushHold Push = "hold"

// Task is a unit of work. The first group of fields comes from task.md and the second from the state file.
type Task struct {
	ID          string
	Title       string
	Description string
	Goal        string
	Repo        string
	Check       string
	// Type is the optional Conventional Commits type from the Type section. It decides the branch prefix.
	Type      string
	Protected []string
	// UnsandboxedCommands lists the command patterns from the Unsandboxed section. The task's sessions run them outside the sandbox.
	UnsandboxedCommands []string
	// After lists the ids of tasks that must be done before sfy starts this task's worker.
	After []string
	// Push is the value of the Push section, or empty when the task file has none.
	Push Push
	// Existing is the name of an existing remote branch from the Branch section. The task works on it and pushes to it.
	Existing string
	// Model is the optional model name of the task's worker from the Model section. It overrides the configured worker model.
	Model string
	// ReviewerModel is the optional model name of the task's reviewer from the Reviewer model section. It overrides the configured reviewer model.
	ReviewerModel string
	// List is the optional name of the list that the task starts in, from the List section. An empty name means the process's start list.
	List string
	// Extra holds the sections that sfy does not know, verbatim, so an extension can add its own.
	Extra string

	State State
	// Before is the state that an escalated task had before it escalated, and is empty in every other state.
	Before State
	Round  int
	// Archived hides a done or cancelled task from the default views. The task keeps its state.
	Archived bool
	// Source is "lead" for the lead, otherwise the creator's name. A drop's stated name has the form drop:<name>.
	Source string
	// SourceID is the Id of the drop that created the task, so a status reply names it. It is empty for any other task.
	SourceID string
	// Progress is the worker's latest progress report.
	Progress string
	// Note is the worker's latest progress, done or pushed report. It is empty until the worker sends a report with text.
	Note string
	// Pushed is the worker's latest push report. Later reports keep it. It is empty until the worker reports a push with text.
	Pushed string
	// Blocked is the blocked report of the task's worker or reviewer that waits for an answer. It is zero when no agent waits.
	Blocked Block
	// SlotWait is when the task asked to go on and found no free slot. It is zero when the task waits for no slot.
	SlotWait time.Time
	// Gone is the waited-on session that an alive check found gone. It is empty while that session runs.
	Gone string
	// Reason is why the task escalated, as the lead or sfy gave it. It is empty in every state but escalated.
	Reason string
	// Pending holds feedback that no worker has read yet. The next worker's first message carries it.
	Pending []string
	// Reopened is true after feedback sent the task back from approved, done or cancelled. Its branch holds earlier work.
	Reopened bool
	// Pushing is true in review after a passed review of a task with a repo, until the worker reports that it pushed.
	Pushing bool
	// Released is true after the operator released the hold. Feedback clears it, so the hold returns.
	Released bool
	// Branch is the git branch of a task with a repo. sfy picks it once, so it never changes. It is empty until then.
	Branch string
	// Lease is the sha that the remote branch of an Existing task had at checkout or at the last push. A push may replace only this sha.
	Lease string
	// PushURL is the push URL of the repo's origin when sfy first prepared the workspace, or the URL that sfy task remote confirmed.
	// It is empty for a task with no repo, for a repo without origin, and for a task that started before sfy kept the record.
	PushURL string
	// Claim is set while a program works on the task outside sfy, and is zero otherwise.
	Claim Claim
	// Dir is the task's workspace folder, empty until sfy creates it.
	Dir     string
	Updated time.Time
	// QueuedAt is when the task entered queued. It is zero in every other state, and for a queued task whose state file holds no such time.
	// The store sets it at each save. A save that moves a task to queued keeps the time that the value already holds, as after a failed start.
	QueuedAt time.Time
	// Checking is true while sfy runs the task's check. The engine sets it on the copies it shows, and no file holds it.
	Checking bool
	// At is the position that sfy moved the task to, or zero for a task whose state fields give its position.
	At process.Position
}

// Claim is the mark of a program that works on a task.
type Claim struct {
	// Ref is the name that the program picked for its claim.
	Ref string
	// Seq is the number of the last event of the program that sfy applied, and 0 after the claim starts.
	Seq int
}

// Block is an agent's blocked report that waits for an answer by the lead or the operator.
type Block struct {
	// Agent is the session name of the worker or the reviewer that reported blocked.
	Agent string
	// Text is the question of the report.
	Text string
	// Since is when the agent first reported blocked. A repeat by the same agent keeps it.
	Since time.Time
	// Worker is true when the task's worker reported the block. A blocked worker holds no slot.
	Worker bool
}

// MissingError reports a required part of a task file that is absent or empty.
type MissingError struct {
	// Section is "Title", "Description" or "Goal".
	Section string
}

func (e *MissingError) Error() string {
	return fmt.Sprintf("task file has no %s", e.Section)
}

// FormatError reports a task file whose structure Parse cannot read.
type FormatError struct {
	// Problem is "duplicate section", "more than one line in" or "text before the title".
	Problem string
	// Section names the duplicated section, and is empty for the other problems.
	Section string
}

func (e *FormatError) Error() string {
	if e.Section != "" {
		return fmt.Sprintf("task file: %s %s", e.Problem, e.Section)
	}
	return "task file: " + e.Problem
}

// fence tracks an open code fence, so a heading inside it stays text.
type fence struct {
	char  byte
	count int
}

// fenceStart returns the fence that a line opens, or false.
func fenceStart(line string) (fence, bool) {
	l := strings.TrimLeft(line, " ")
	if len(line)-len(l) > 3 || len(l) < 3 || (l[0] != '`' && l[0] != '~') {
		return fence{}, false
	}
	n := len(l) - len(strings.TrimLeft(l, string(l[0])))
	return fence{l[0], n}, n >= 3
}

// closes reports whether a line is a bare fence that ends f.
func (f fence) closes(line string) bool {
	g, ok := fenceStart(line)
	return ok && g.char == f.char && g.count >= f.count && strings.TrimSpace(line) == strings.Repeat(string(f.char), g.count)
}

// Parse reads a task file.
func Parse(md string) (Task, error) {
	var t Task
	var extra []string
	sections := map[string]string{}
	var name string
	var buf []string
	var open *fence
	titled := false
	var dup string

	flush := func() {
		if name == "" {
			return
		}
		body := strings.Trim(strings.Join(buf, "\n"), "\n")
		switch name {
		case "Description", "Goal", "Repo", "Check", "Type", "Protected", "Unsandboxed", "After", "Push", "Branch", "Model", "Reviewer model", "List":
			if _, seen := sections[name]; seen && dup == "" {
				dup = name
			}
			sections[name] = body
		default:
			extra = append(extra, "## "+name+"\n\n"+body)
		}
	}

	for _, line := range strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n") {
		if open != nil {
			buf = append(buf, line)
			if open.closes(line) {
				open = nil
			}
			continue
		}
		if f, ok := fenceStart(line); ok {
			open = &f
			if !titled {
				return Task{}, &FormatError{Problem: "text before the title"}
			}
			buf = append(buf, line)
			continue
		}
		switch {
		case !titled && strings.HasPrefix(line, "# "):
			titled = true
			t.Title = strings.TrimSpace(line[2:])
		case !titled && strings.TrimSpace(line) != "":
			return Task{}, &FormatError{Problem: "text before the title"}
		case strings.HasPrefix(line, "## "):
			flush()
			name = strings.TrimSpace(line[3:])
			buf = nil
		default:
			buf = append(buf, line)
		}
	}
	flush()
	if dup != "" {
		return Task{}, &FormatError{Problem: "duplicate section", Section: dup}
	}

	if t.Title == "" {
		return Task{}, &MissingError{Section: "Title"}
	}
	for _, req := range []string{"Description", "Goal"} {
		if strings.TrimSpace(sections[req]) == "" {
			return Task{}, &MissingError{Section: req}
		}
	}
	t.Description = sections["Description"]
	t.Goal = sections["Goal"]
	var err error
	if t.Repo, err = oneLine("Repo", sections["Repo"]); err != nil {
		return Task{}, err
	}
	if t.Check, err = oneLine("Check", sections["Check"]); err != nil {
		return Task{}, err
	}
	typ, err := oneLine("Type", sections["Type"])
	if err != nil {
		return Task{}, err
	}
	if typ = strings.ToLower(typ); typ != "" {
		if !slices.Contains(Types, typ) {
			return Task{}, &FormatError{Problem: "invalid section", Section: "Type"}
		}
		t.Type = typ
	}
	push, err := oneLine("Push", sections["Push"])
	if err != nil {
		return Task{}, err
	}
	switch strings.ToLower(push) {
	case "":
	case "hold":
		t.Push = PushHold
	default:
		return Task{}, &FormatError{Problem: "invalid section", Section: "Push"}
	}
	if t.Existing, err = oneLine("Branch", sections["Branch"]); err != nil {
		return Task{}, err
	}
	if t.Existing != "" {
		if t.Repo == "" {
			return Task{}, &FormatError{Problem: "no ## Repo section for", Section: "Branch"}
		}
		if !validBranch.MatchString(t.Existing) || strings.Contains(t.Existing, "..") || strings.HasSuffix(t.Existing, "/") || strings.HasSuffix(t.Existing, ".lock") {
			return Task{}, &FormatError{Problem: "invalid section", Section: "Branch"}
		}
	}
	if t.Model, err = modelName("Model", sections["Model"]); err != nil {
		return Task{}, err
	}
	if t.ReviewerModel, err = modelName("Reviewer model", sections["Reviewer model"]); err != nil {
		return Task{}, err
	}
	if t.List, err = oneLine("List", sections["List"]); err != nil {
		return Task{}, err
	}
	if t.List != "" && !process.ValidName(t.List) {
		return Task{}, &FormatError{Problem: "invalid section", Section: "List"}
	}
	t.Protected = listItems(sections["Protected"])
	if t.UnsandboxedCommands, err = commandPatterns(sections["Unsandboxed"]); err != nil {
		return Task{}, err
	}
	for _, id := range strings.FieldsFunc(sections["After"], func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
		if id != "-" {
			t.After = append(t.After, id)
		}
	}
	t.Extra = strings.Join(extra, "\n\n")
	return t, nil
}

// listItems returns the lines of a section body, each without its "- " marker and backticks. It skips blank lines.
func listItems(body string) []string {
	var items []string
	for _, line := range strings.Split(body, "\n") {
		p := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- "))
		if p = strings.TrimSpace(strings.Trim(p, "`")); p != "" {
			items = append(items, p)
		}
	}
	return items
}

// commandPatterns reads the command patterns of the Unsandboxed section.
// It refuses forms that widen what the patterns cover: a code fence, a Bash(...) wrapper and a wildcard in the command name.
func commandPatterns(body string) ([]string, error) {
	for _, line := range strings.Split(body, "\n") {
		if _, ok := fenceStart(line); ok {
			return nil, &FormatError{Problem: "a code fence in", Section: "Unsandboxed"}
		}
	}
	patterns := listItems(body)
	for _, p := range patterns {
		if strings.HasPrefix(p, "Bash(") {
			return nil, &FormatError{Problem: "a Bash(...) wrapper in", Section: "Unsandboxed"}
		}
		if strings.Contains(strings.Fields(p)[0], "*") {
			return nil, &FormatError{Problem: "a command name with * in", Section: "Unsandboxed"}
		}
	}
	return patterns, nil
}

// validBranch limits a branch name to plain characters, so it cannot act as a git option or a permission rule pattern.
var validBranch = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._/-]*$`)

// validModel limits a model name to plain characters, so it cannot act as a command line flag.
var validModel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.\[\]-]*$`)

// modelName reads the one-line body of a model section and refuses a name with other characters.
func modelName(section, body string) (string, error) {
	name, err := oneLine(section, body)
	if err != nil {
		return "", err
	}
	if name != "" && !validModel.MatchString(name) {
		return "", &FormatError{Problem: "invalid section", Section: section}
	}
	return name, nil
}

// WorkerModel returns the model of the task's worker. The Model section wins over the configured model.
func (t Task) WorkerModel(configured string) string { return cmp.Or(t.Model, configured) }

// ReviewerModelOr returns the model of the task's reviewer. The Reviewer model section wins over the configured model.
func (t Task) ReviewerModelOr(configured string) string { return cmp.Or(t.ReviewerModel, configured) }

// HoldsPush reports that sfy must not let a worker push yet, because the operator has not released the hold.
func (t Task) HoldsPush() bool { return t.Push == PushHold && !t.Released }

// AsksPush reports whether the worker pushes the task branch after a passed review.
// A file without the section pushes, as every task did before the section had values.
func (t Task) AsksPush() bool { return t.Push != "none" }

// Number returns the number in a task id such as t12, or 0 for any other text.
func Number(id string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(id, "t"))
	return n
}

// WaitingOn returns the ids in the task's After list whose task is not done, in list order.
// An id that names no task in all counts as not done. An archived done task counts as done.
func (t Task) WaitingOn(all []Task) []string {
	var waiting []string
	for _, id := range t.After {
		if !slices.ContainsFunc(all, func(o Task) bool { return o.ID == id && o.State == Done }) {
			waiting = append(waiting, id)
		}
	}
	return waiting
}

// StatedSource returns the source of a task that a drop created, such as drop:alerts, and an empty string for any other task.
func (t Task) StatedSource() string {
	if strings.HasPrefix(t.Source, drop.SenderPrefix) {
		return t.Source
	}
	return ""
}

// FactorySource returns the source of a task that came from the lead of another factory, such as a/lead, and an empty string for any other task.
// A factory name holds no slash and no colon, so a drop source or a session name never matches.
func (t Task) FactorySource() string {
	factory, agent, ok := strings.Cut(t.Source, "/")
	if !ok || factory == "" || agent != "lead" || strings.Contains(factory, ":") {
		return ""
	}
	return t.Source
}

// ShownTitle returns the title for a list or a table. A task from a drop or another factory names its source, as in "Disk full (from drop:alerts)".
func (t Task) ShownTitle() string {
	if s := cmp.Or(t.StatedSource(), t.FactorySource()); s != "" {
		return t.Title + " (from " + s + ")"
	}
	return t.Title
}

// Label returns the state for a list or a table. A queued task that waits on others shows them, as in "queued (after t6, t8)".
// A task that waits for a slot to go on shows it, as in "working (waits for a slot)".
func (t Task) Label(all []Task) string {
	if waiting := t.WaitingOn(all); t.State == Queued && len(waiting) > 0 {
		return fmt.Sprintf("%s (after %s)", t.State, strings.Join(waiting, ", "))
	}
	if !t.SlotWait.IsZero() {
		return fmt.Sprintf("%s (waits for a slot)", t.State)
	}
	if t.Checking {
		return fmt.Sprintf("%s (check runs)", t.State)
	}
	if t.Claim.Ref != "" {
		return fmt.Sprintf("%s (claimed)", t.State)
	}
	return string(t.State)
}

// oneLine returns the single non-empty line of a section body, or empty for a blank body.
func oneLine(section, body string) (string, error) {
	var lines []string
	for _, l := range strings.Split(body, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	switch len(lines) {
	case 0:
		return "", nil
	case 1:
		return lines[0], nil
	}
	return "", &FormatError{Problem: "more than one line in", Section: section}
}

// WithFileFieldsOf returns a copy of t whose fields from the task file come from edited.
// Every state field of t stays, so a new state field survives an edit without a change here.
func (t Task) WithFileFieldsOf(edited Task) Task {
	t.Title, t.Description, t.Goal = edited.Title, edited.Description, edited.Goal
	t.Repo, t.Check, t.Protected = edited.Repo, edited.Check, edited.Protected
	t.UnsandboxedCommands = edited.UnsandboxedCommands
	t.After, t.Type, t.Extra, t.Push = edited.After, edited.Type, edited.Extra, edited.Push
	t.Existing, t.Model, t.ReviewerModel, t.List = edited.Existing, edited.Model, edited.ReviewerModel, edited.List
	return t
}

// Markdown writes the task file that Parse reads.
func (t Task) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n## Description\n\n%s\n\n## Goal\n\n%s\n", t.Title, t.Description, t.Goal)
	if t.Repo != "" {
		fmt.Fprintf(&b, "\n## Repo\n\n%s\n", t.Repo)
	}
	if t.Existing != "" {
		fmt.Fprintf(&b, "\n## Branch\n\n%s\n", t.Existing)
	}
	if t.Check != "" {
		fmt.Fprintf(&b, "\n## Check\n\n%s\n", t.Check)
	}
	if t.Model != "" {
		fmt.Fprintf(&b, "\n## Model\n\n%s\n", t.Model)
	}
	if t.ReviewerModel != "" {
		fmt.Fprintf(&b, "\n## Reviewer model\n\n%s\n", t.ReviewerModel)
	}
	if t.Type != "" {
		fmt.Fprintf(&b, "\n## Type\n\n%s\n", t.Type)
	}
	if t.List != "" {
		fmt.Fprintf(&b, "\n## List\n\n%s\n", t.List)
	}
	if t.Push != "" {
		fmt.Fprintf(&b, "\n## Push\n\n%s\n", t.Push)
	}
	if len(t.Protected) > 0 {
		b.WriteString("\n## Protected\n\n")
		for _, p := range t.Protected {
			fmt.Fprintf(&b, "- %s\n", p)
		}
	}
	if len(t.UnsandboxedCommands) > 0 {
		b.WriteString("\n## Unsandboxed\n\n")
		for _, c := range t.UnsandboxedCommands {
			fmt.Fprintf(&b, "- %s\n", c)
		}
	}
	if len(t.After) > 0 {
		b.WriteString("\n## After\n\n")
		for _, id := range t.After {
			fmt.Fprintf(&b, "%s\n", id)
		}
	}
	if t.Extra != "" {
		fmt.Fprintf(&b, "\n%s\n", t.Extra)
	}
	return b.String()
}
