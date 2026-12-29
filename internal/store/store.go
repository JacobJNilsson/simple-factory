// Package store keeps sfy state in plain files.
package store

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/process"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// ErrNotFound reports an unknown task id.
var ErrNotFound = errors.New("store: task not found")

// Message is one message between agents.
type Message struct {
	ID, From, To, Body string
	Created            time.Time
}

// Verdict is a reviewer's judgment of one round, or feedback that the operator or the lead sent.
type Verdict struct {
	Round int
	Pass  bool
	// Feedback is true for feedback from sfy task feedback. Round is the round that the task had when the feedback came.
	Feedback bool
	Body     string
}

// SharedFile is a file that the lead shared with a task.
type SharedFile struct {
	Name, Path string
	// Size is the number of bytes in the file.
	Size int64
}

// QueueNote records the note that sfy sent the lead about the queued tasks that wait for a slot. The zero value means that sfy sent none.
type QueueNote struct {
	Sent bool `json:"sent"`
	// First is the queued task that had waited longest when sfy last looked. It is empty when Sent is false.
	First string `json:"first"`
	// Blocked holds the tasks whose blocked agent held a slot when sfy last looked.
	Blocked []string `json:"blocked"`
}

// Store holds tasks, verdicts, messages and the queue note. The sfy process is its only writer.
type Store interface {
	NextID() (string, error)
	Create(task.Task) error
	Task(id string) (task.Task, error)
	Tasks() ([]task.Task, error)
	// Save writes task.md and the state file, so it also replaces the file of a new task.
	Save(task.Task) error
	// TaskFile returns the path of the task's task.md. It does not check that the file exists.
	// CONTRACT: the provider lets the task's session read this file, so another store must still give a file.
	TaskFile(id string) (string, error)
	// SharedDir returns the path of the folder for the files that the lead shared with the task, without a check that it exists.
	// CONTRACT: the provider lets the task's session read this folder, so another store must still give a folder.
	SharedDir(id string) (string, error)
	// SharedFiles returns the files in the task's shared folder ordered by name. It returns nil when the folder does not exist.
	SharedFiles(id string) ([]SharedFile, error)
	// Share writes data as the file name in the task's shared folder, replaces a file of that name, and returns its path.
	Share(id, name string, data []byte) (path string, err error)
	AddVerdict(id string, round int, pass bool, body string) error
	// AddFeedback records feedback that a task got in the given round. Verdicts returns it with the verdicts.
	AddFeedback(id string, round int, body string) error
	Send(Message) error
	Unread(agent string) ([]Message, error)
	MarkRead(agent string, ids []string) error
	// MarkUnread puts read messages back among the unread ones. It skips an id that is not read.
	MarkUnread(agent string, ids []string) error
	// Verdicts returns the task's verdicts and feedback ordered by round. Feedback follows the verdict of its round.
	Verdicts(id string) ([]Verdict, error)
	// AddResult records the result text of an agent of the task and returns the path of the file that holds it.
	AddResult(id, agent, body string) (path string, err error)
	// Results returns the task's results in the order that the agents ended.
	Results(id string) ([]Result, error)
	WriteStatus(text string) error
	// WriteStatusJSON replaces status.json with data.
	WriteStatusJSON(data []byte) error
	// QueueNote returns the stored queue note, or the zero QueueNote when none is stored.
	QueueNote() (QueueNote, error)
	SaveQueueNote(QueueNote) error
	// DialogOpen reports whether a permission prompt or a question menu is open in the session of agent.
	DialogOpen(agent string) (bool, error)
	// SetDialog records whether such a dialog is open. Hook commands call it while no sfy process may run.
	SetDialog(agent string, open bool) error
	// StartUnproven reports whether sfy started the session of agent and has seen no proof of that start.
	// It is false for a session with no record of its start.
	StartUnproven(agent string) (bool, error)
	SetStartUnproven(agent string, unproven bool) error
	// PauseNoted reports whether the engine told the lead of a pause and not yet of its end.
	PauseNoted() (bool, error)
	SetPauseNoted(noted bool) error
	// RestartNote returns the restart note that waits for the lead, or "" when none waits.
	RestartNote() (string, error)
	// SetRestartNote replaces that note, and "" removes it.
	SetRestartNote(note string) error
	// Parked returns what a pause holds back for task id, by session. Park replaces the entry of a session, and Unpark removes it.
	Parked(id string) (map[string]ParkEntry, error)
	Park(id, session string, p ParkEntry) error
	Unpark(id, session string) error
	// Texts returns the stored texts of the agent's session ordered by id.
	Texts(agent string) ([]Text, error)
	// SaveText adds the text, or replaces the text of the same To and ID.
	// CONTRACT: a Body can be private, so another store must still let only its owner read it.
	SaveText(Text) error
	// DropTexts removes texts of the agent's session. It skips an id that is not stored.
	DropTexts(agent string, ids []string) error
}

// Result is the text that one agent of a task ended with. N counts the results of the task from 1.
type Result struct {
	N           int
	Agent, Path string
	Body        string
}

type files struct {
	dir      string
	archived *archivedTasks
}

// archivedTasks holds the archived tasks that a store read from disk, by id.
type archivedTasks struct {
	// mu also keeps Tasks from reading a task while Save or Create writes it, so byID never keeps the old files.
	mu   sync.Mutex
	byID map[string]task.Task
}

// Files returns a Store that keeps its files under dir.
// Its Tasks method reads an archived task from disk once and keeps it until the store saves that task.
// CONTRACT: SPEC.md keeps the store behind one Go interface so another store can replace it.
func Files(dir string) Store {
	return files{dir: dir, archived: &archivedTasks{byID: map[string]task.Task{}}}
}

type stateFile struct {
	State    task.State `json:"state"`
	Before   task.State `json:"before,omitempty"`
	Round    int        `json:"round"`
	Archived bool       `json:"archived,omitempty"`
	Source   string     `json:"source"`
	SourceID string     `json:"source_id,omitempty"`
	Progress string     `json:"progress,omitempty"`
	Note     string     `json:"note,omitempty"`
	Pushed   string     `json:"pushed,omitempty"`
	// Blocked is nil when the task's Blocked field is zero, so the file leaves it out.
	Blocked *blockFile `json:"blocked,omitempty"`
	// SlotWait is nil when the task's SlotWait field is zero, so the file leaves it out.
	SlotWait *time.Time `json:"slot_wait,omitempty"`
	// QueuedAt is nil when the task's QueuedAt field is zero, so the file leaves it out.
	QueuedAt *time.Time `json:"queued_at,omitempty"`
	// Gone is the task's field of the same name.
	Gone     string   `json:"gone,omitempty"`
	Reason   string   `json:"reason,omitempty"`
	Dir      string   `json:"dir,omitempty"`
	Pending  []string `json:"pending,omitempty"`
	Reopened bool     `json:"reopened,omitempty"`
	// Pushing is the task's flag of the same name.
	Pushing bool `json:"pushing,omitempty"`
	// Released is the task's flag of the same name.
	Released bool `json:"released,omitempty"`
	// Branch is the task's field of the same name.
	Branch string `json:"branch,omitempty"`
	// Lease is the task's field of the same name.
	Lease string `json:"lease,omitempty"`
	// PushURL is the task's field of the same name. A file from before the field has none, and the task then has an empty PushURL.
	PushURL string `json:"push_url,omitempty"`
	// Claim is nil when the task's Claim field is zero, so the file leaves it out.
	Claim   *claimFile `json:"claim,omitempty"`
	Updated time.Time  `json:"updated"`
	// List and Agent hold a position that the state fields cannot give. They stay empty for each position of the default process.
	List  string `json:"list,omitempty"`
	Agent string `json:"agent,omitempty"`
}

// claimFile is a task.Claim in state.json.
type claimFile struct {
	Ref string `json:"ref"`
	Seq int    `json:"seq"`
}

func claimOf(t task.Task) *claimFile {
	if t.Claim == (task.Claim{}) {
		return nil
	}
	return &claimFile{Ref: t.Claim.Ref, Seq: t.Claim.Seq}
}

// blockFile is a task.Block in state.json.
type blockFile struct {
	Agent string    `json:"agent"`
	Text  string    `json:"text"`
	Since time.Time `json:"since"`
	// Worker is absent in a file from an older sfy, so its blocked worker keeps its slot.
	Worker bool `json:"worker,omitempty"`
}

// blockOf returns the block that state.json holds for a task, or nil when no agent waits.
func blockOf(t task.Task) *blockFile {
	if t.Blocked == (task.Block{}) {
		return nil
	}
	return &blockFile{Agent: t.Blocked.Agent, Text: t.Blocked.Text, Since: t.Blocked.Since, Worker: t.Blocked.Worker}
}

// optionalTime returns nil for the zero time, so state.json leaves the key out.
func optionalTime(at time.Time) *time.Time {
	if at.IsZero() {
		return nil
	}
	return &at
}

// queuedTime returns the queue time that a save of t into dir records. It is zero for a task in another state than queued.
// A task that stays queued keeps the time of its state file, which can be none.
// A task that moves to queued gets the time of its own value, or else the time of this change.
func queuedTime(dir string, t task.Task) (time.Time, error) {
	if t.State != task.Queued {
		return time.Time{}, nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return time.Time{}, err
	}
	var old stateFile
	if err == nil {
		if err := json.Unmarshal(raw, &old); err != nil {
			return time.Time{}, err
		}
	}
	switch {
	case old.State != task.Queued:
		return cmp.Or(t.QueuedAt, t.Updated), nil
	case old.QueuedAt == nil:
		return time.Time{}, nil
	}
	return *old.QueuedAt, nil
}

// ownPosition returns the position that state.json must hold beside the state fields, or the zero position when the state fields give it.
func ownPosition(t task.Task) process.Position {
	if at := t.Position(); at != t.StatePosition() {
		return at
	}
	return process.Position{}
}

var (
	taskID   = regexp.MustCompile(`^t[0-9]+$`)
	safeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

// WriteFile replaces a file of a factory folder, so a reader never sees half of it.
func WriteFile(path string, data []byte) error { return writeFile(path, data) }

// writeFile writes through a temporary name and a rename, so a reader never sees half a file.
// It syncs the file and then the folder, so a crash after the rename keeps the data.
func writeFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	return syncDir(dir)
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	if err := d.Sync(); err != nil {
		_ = d.Close()
		return err
	}
	return d.Close()
}

func (f files) taskDir(id string) (string, error) {
	if !taskID.MatchString(id) {
		return "", ErrNotFound
	}
	return filepath.Join(f.dir, "tasks", id), nil
}

// TaskFile returns the path of task.md for a task id.
func (f files) TaskFile(id string) (string, error) {
	d, err := f.taskDir(id)
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "task.md"), nil
}

// SharedDir returns the path of the shared folder for a task id.
func (f files) SharedDir(id string) (string, error) {
	d, err := f.taskDir(id)
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "shared"), nil
}

func (f files) Share(id, name string, data []byte) (string, error) {
	if _, err := f.Task(id); err != nil {
		return "", err
	}
	dir, err := f.SharedDir(id)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	return path, writeFile(path, data)
}

// SharedFiles lists the regular files in the shared folder. It skips the temporary files of writeFile.
func (f files) SharedFiles(id string) ([]SharedFile, error) {
	dir, err := f.SharedDir(id)
	if err != nil {
		return nil, err
	}
	entries, err := readDir(dir)
	if err != nil {
		return nil, err
	}
	var out []SharedFile
	for _, e := range entries {
		if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".tmp-") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return nil, err
		}
		out = append(out, SharedFile{Name: e.Name(), Path: filepath.Join(dir, e.Name()), Size: info.Size()})
	}
	return out, nil
}

// readDir returns the entries of a folder ordered by name. It returns none when the folder does not exist.
func readDir(dir string) ([]fs.DirEntry, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return entries, err
}

// existingTaskDir returns the folder of a task that exists. A folder without state.json is no task.
func (f files) existingTaskDir(id string) (string, error) {
	d, err := f.taskDir(id)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(filepath.Join(d, "state.json")); errors.Is(err, fs.ErrNotExist) {
		return "", ErrNotFound
	} else if err != nil {
		return "", err
	}
	return d, nil
}

// The counter file, not a folder scan, keeps an id from returning after its task is gone.
func (f files) NextID() (string, error) {
	path := filepath.Join(f.dir, "next-id")
	n := 0
	if b, err := os.ReadFile(path); err == nil {
		n, err = strconv.Atoi(strings.TrimSpace(string(b)))
		if err != nil {
			return "", fmt.Errorf("store: read %s: %w", path, err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	n++
	if err := writeFile(path, []byte(strconv.Itoa(n)+"\n")); err != nil {
		return "", err
	}
	return "t" + strconv.Itoa(n), nil
}

// Create builds the folder under a temporary name and renames it into place,
// so a crash never leaves a task folder with missing files.
func (f files) Create(t task.Task) error {
	f.archived.mu.Lock()
	defer f.archived.mu.Unlock()
	delete(f.archived.byID, t.ID)

	d, err := f.taskDir(t.ID)
	if err != nil {
		return fmt.Errorf("store: invalid task id %q", t.ID)
	}
	if _, err := f.existingTaskDir(t.ID); err == nil {
		return fmt.Errorf("store: task %s already exists", t.ID)
	}
	parent := filepath.Dir(d)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, ".tmp-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if err := writeTask(tmp, t); err != nil {
		return err
	}
	if err := os.Rename(tmp, d); err != nil {
		return err
	}
	return syncDir(parent)
}

func (f files) Save(t task.Task) error {
	f.archived.mu.Lock()
	defer f.archived.mu.Unlock()
	delete(f.archived.byID, t.ID)

	d, err := f.existingTaskDir(t.ID)
	if err != nil {
		return err
	}
	return writeTask(d, t)
}

// checkRoundTrip refuses a task whose file would read back with other fields, such as a
// Description that holds a section heading of its own.
func checkRoundTrip(t task.Task) error {
	back, err := task.Parse(t.Markdown())
	if err != nil {
		return fmt.Errorf("store: task %s does not parse back: %w", t.ID, err)
	}
	same := back.Title == t.Title && back.Description == t.Description && back.Goal == t.Goal &&
		back.Repo == t.Repo && back.Existing == t.Existing && back.Check == t.Check && back.Type == t.Type && back.Push == t.Push && back.Model == t.Model && back.ReviewerModel == t.ReviewerModel && back.Extra == t.Extra &&
		slices.Equal(back.Protected, t.Protected) && slices.Equal(back.UnsandboxedCommands, t.UnsandboxedCommands) && slices.Equal(back.After, t.After)
	if !same {
		return fmt.Errorf("store: task %s does not parse back to the same fields", t.ID)
	}
	return nil
}

// normalize trims the fields the way Parse reads them, so a goal with a trailing newline is no conflict.
func normalize(t task.Task) task.Task {
	t.Title = strings.TrimSpace(t.Title)
	t.Description = strings.TrimSpace(t.Description)
	t.Goal = strings.TrimSpace(t.Goal)
	t.Repo = strings.TrimSpace(t.Repo)
	t.Existing = strings.TrimSpace(t.Existing)
	t.Check = strings.TrimSpace(t.Check)
	t.Type = strings.TrimSpace(t.Type)
	t.Model = strings.TrimSpace(t.Model)
	t.ReviewerModel = strings.TrimSpace(t.ReviewerModel)
	t.Extra = strings.TrimSpace(t.Extra)
	var protected []string
	for _, p := range t.Protected {
		if p = strings.TrimSpace(p); p != "" {
			protected = append(protected, p)
		}
	}
	t.Protected = protected
	return t
}

func writeTask(dir string, t task.Task) error {
	t = normalize(t)
	if err := checkRoundTrip(t); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(dir, "task.md"), []byte(t.Markdown())); err != nil {
		return err
	}
	queuedAt, err := queuedTime(dir, t)
	if err != nil {
		return err
	}
	at := ownPosition(t)
	b, err := json.MarshalIndent(stateFile{
		State: t.State, Before: t.Before, Round: t.Round, Archived: t.Archived, Source: t.Source, SourceID: t.SourceID, Progress: t.Progress,
		Note: t.Note, Pushed: t.Pushed, Blocked: blockOf(t), SlotWait: optionalTime(t.SlotWait), QueuedAt: optionalTime(queuedAt), Gone: t.Gone, Reason: t.Reason,
		Dir: t.Dir, Pending: t.Pending, Reopened: t.Reopened, Pushing: t.Pushing, Released: t.Released, Branch: t.Branch, Lease: t.Lease, PushURL: t.PushURL, Claim: claimOf(t), Updated: t.Updated,
		List: at.List, Agent: at.Agent,
	}, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(dir, "state.json"), append(b, '\n'))
}

func (f files) Task(id string) (task.Task, error) {
	d, err := f.existingTaskDir(id)
	if err != nil {
		return task.Task{}, err
	}
	md, err := os.ReadFile(filepath.Join(d, "task.md"))
	if err != nil {
		return task.Task{}, err
	}
	t, err := task.Parse(string(md))
	if err != nil {
		return task.Task{}, fmt.Errorf("store: task %s: %w", id, err)
	}
	raw, err := os.ReadFile(filepath.Join(d, "state.json"))
	if err != nil {
		return task.Task{}, err
	}
	var st stateFile
	if err := json.Unmarshal(raw, &st); err != nil {
		return task.Task{}, fmt.Errorf("store: task %s state: %w", id, err)
	}
	t.ID = id
	st.apply(&t)
	return t, nil
}

// apply copies the state fields of st onto t. It leaves the fields that task.md holds as they are.
func (st stateFile) apply(t *task.Task) {
	// A task that the lead created before the rename has the old name as its source.
	t.State, t.Before, t.Round, t.Archived, t.Source = st.State, st.Before, st.Round, st.Archived, protocol.AgentName(st.Source)
	t.SourceID, t.Reason, t.Note, t.Pushed, t.Gone = st.SourceID, st.Reason, st.Note, st.Pushed, st.Gone
	if st.Blocked != nil {
		t.Blocked = task.Block{Agent: st.Blocked.Agent, Text: st.Blocked.Text, Since: st.Blocked.Since, Worker: st.Blocked.Worker}
	}
	if st.SlotWait != nil {
		t.SlotWait = *st.SlotWait
	}
	if st.QueuedAt != nil {
		t.QueuedAt = *st.QueuedAt
	}
	t.Progress, t.Dir, t.Pending, t.Reopened, t.Pushing, t.Released, t.Branch, t.Lease, t.Updated = st.Progress, st.Dir, st.Pending, st.Reopened, st.Pushing, st.Released, st.Branch, st.Lease, st.Updated
	t.PushURL = st.PushURL
	if st.Claim != nil {
		t.Claim = task.Claim{Ref: st.Claim.Ref, Seq: st.Claim.Seq}
	}
	if st.List != "" && st.Agent != "" {
		t.At = process.Position{List: st.List, Agent: st.Agent}
	}
}

func (f files) Tasks() ([]task.Task, error) {
	entries, err := os.ReadDir(filepath.Join(f.dir, "tasks"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	f.archived.mu.Lock()
	defer f.archived.mu.Unlock()
	var out []task.Task
	for _, e := range entries {
		if !e.IsDir() || !taskID.MatchString(e.Name()) {
			continue
		}
		t, kept := f.archived.byID[e.Name()]
		if !kept {
			t, err = f.Task(e.Name())
			if errors.Is(err, ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if t.Archived {
				f.archived.byID[t.ID] = t
			}
		}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return number(out[i].ID) < number(out[j].ID) })
	return out, nil
}

// number returns the numeric part of a task id, or 0 for an id that has none.
func number(id string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(id, "t"))
	return n
}

func (f files) AddVerdict(id string, round int, pass bool, body string) error {
	d, err := f.existingTaskDir(id)
	if err != nil {
		return err
	}
	result := "fail"
	if pass {
		result = "pass"
	}
	return writeFile(filepath.Join(d, "verdicts", fmt.Sprintf("%d-%s.md", round, result)), []byte(body))
}

func (f files) AddFeedback(id string, round int, body string) error {
	d, err := f.existingTaskDir(id)
	if err != nil {
		return err
	}
	// A task takes any number of feedbacks in one round, so a number keeps their order.
	n := 1
	if entries, err := os.ReadDir(filepath.Join(d, "verdicts")); err == nil {
		for _, e := range entries {
			if strings.Contains(e.Name(), "-feedback-") {
				n++
			}
		}
	}
	return writeFile(filepath.Join(d, "verdicts", fmt.Sprintf("%d-feedback-%04d.md", round, n)), []byte(body))
}

// resultName is the file name of a result: its number, a dash and the agent name.
var resultName = regexp.MustCompile(`^([0-9]+)-([a-z][a-z0-9-]*)\.md$`)

// AddResult writes results/<n>-<agent>.md, where n is one more than the number of results so far.
func (f files) AddResult(id, agent, body string) (string, error) {
	d, err := f.existingTaskDir(id)
	if err != nil {
		return "", err
	}
	results, err := f.Results(id)
	if err != nil {
		return "", err
	}
	path := filepath.Join(d, "results", fmt.Sprintf("%d-%s.md", len(results)+1, agent))
	if !resultName.MatchString(filepath.Base(path)) {
		return "", fmt.Errorf("store: invalid agent name %q", agent)
	}
	return path, writeFile(path, []byte(body))
}

func (f files) Results(id string) ([]Result, error) {
	d, err := f.existingTaskDir(id)
	if err != nil {
		return nil, err
	}
	entries, err := readDir(filepath.Join(d, "results"))
	if err != nil {
		return nil, err
	}
	var out []Result
	for _, e := range entries {
		m := resultName.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		path := filepath.Join(d, "results", e.Name())
		body, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		n, _ := strconv.Atoi(m[1])
		out = append(out, Result{N: n, Agent: m[2], Path: path, Body: string(body)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].N < out[j].N })
	return out, nil
}

func (f files) inbox(agent string) (string, error) {
	if !safeName.MatchString(agent) {
		return "", fmt.Errorf("store: invalid agent name %q", agent)
	}
	return filepath.Join(f.dir, "inbox", agent), nil
}

// A message file holds a From line, a Created line, a blank line and then the body.
func (f files) Send(m Message) error {
	if !safeName.MatchString(m.ID) {
		return fmt.Errorf("store: invalid message id %q", m.ID)
	}
	d, err := f.inbox(m.To)
	if err != nil {
		return err
	}
	if strings.ContainsAny(m.From, "\r\n") {
		return fmt.Errorf("store: message from %q holds a newline", m.From)
	}
	for _, p := range []string{filepath.Join(d, m.ID+".md"), filepath.Join(d, "read", m.ID+".md")} {
		if _, err := os.Stat(p); err == nil {
			return fmt.Errorf("store: message %s already exists", m.ID)
		}
	}
	text := fmt.Sprintf("From: %s\nCreated: %s\n\n%s", m.From, m.Created.Format(time.RFC3339Nano), m.Body)
	return writeFile(filepath.Join(d, m.ID+".md"), []byte(text))
}

func (f files) Unread(agent string) ([]Message, error) {
	d, err := f.inbox(agent)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(d)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var out []Message
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(d, e.Name()))
		if err != nil {
			return nil, err
		}
		m, err := parseMessage(string(raw))
		if err != nil {
			return nil, fmt.Errorf("store: message %s: %w", e.Name(), err)
		}
		m.ID, m.To = strings.TrimSuffix(e.Name(), ".md"), agent
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Created.Equal(out[j].Created) {
			return out[i].Created.Before(out[j].Created)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func parseMessage(s string) (Message, error) {
	head, body, ok := strings.Cut(s, "\n\n")
	if !ok {
		return Message{}, errors.New("no blank line after the header")
	}
	var m Message
	for _, line := range strings.Split(head, "\n") {
		switch k, v, _ := strings.Cut(line, ": "); k {
		case "From":
			m.From = v
		case "Created":
			t, err := time.Parse(time.RFC3339Nano, v)
			if err != nil {
				return Message{}, err
			}
			m.Created = t
		}
	}
	m.Body = body
	return m, nil
}

func (f files) MarkRead(agent string, ids []string) error {
	return f.moveMessages(agent, ".", "read", ids)
}

func (f files) MarkUnread(agent string, ids []string) error {
	return f.moveMessages(agent, "read", ".", ids)
}

// moveMessages moves the messages from one folder of the agent's inbox to another.
func (f files) moveMessages(agent, from, to string, ids []string) error {
	d, err := f.inbox(agent)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(d, "read"), 0o700); err != nil {
		return err
	}
	for _, id := range ids {
		if !safeName.MatchString(id) {
			return fmt.Errorf("store: invalid message id %q", id)
		}
		err := os.Rename(filepath.Join(d, from, id+".md"), filepath.Join(d, to, id+".md"))
		// A message that already moved stays there, so a retry is harmless.
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (f files) WriteStatus(text string) error {
	return writeFile(filepath.Join(f.dir, "status.md"), []byte(text))
}

const queueNoteFile = "queue-note.json"

func (f files) QueueNote() (QueueNote, error) {
	raw, err := os.ReadFile(filepath.Join(f.dir, queueNoteFile))
	if errors.Is(err, fs.ErrNotExist) {
		return QueueNote{}, nil
	}
	if err != nil {
		return QueueNote{}, err
	}
	var note QueueNote
	if err := json.Unmarshal(raw, &note); err != nil {
		return QueueNote{}, fmt.Errorf("store: %s: %w", queueNoteFile, err)
	}
	return note, nil
}

func (f files) SaveQueueNote(note QueueNote) error {
	data, err := json.Marshal(note)
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(f.dir, queueNoteFile), data)
}

func (f files) Verdicts(id string) ([]Verdict, error) {
	d, err := f.existingTaskDir(id)
	if err != nil {
		return nil, err
	}
	entries, err := readDir(filepath.Join(d, "verdicts"))
	if err != nil {
		return nil, err
	}
	var out []Verdict
	for _, e := range entries {
		var v Verdict
		var result string
		if _, err := fmt.Sscanf(strings.TrimSuffix(e.Name(), ".md"), "%d-%s", &v.Round, &result); err != nil || (result != "pass" && result != "fail" && !strings.HasPrefix(result, "feedback-")) {
			continue
		}
		body, err := os.ReadFile(filepath.Join(d, "verdicts", e.Name()))
		if err != nil {
			return nil, err
		}
		v.Pass, v.Feedback, v.Body = result == "pass", strings.HasPrefix(result, "feedback-"), string(body)
		out = append(out, v)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Round != out[j].Round {
			return out[i].Round < out[j].Round
		}
		return !out[i].Feedback && out[j].Feedback
	})
	return out, nil
}
