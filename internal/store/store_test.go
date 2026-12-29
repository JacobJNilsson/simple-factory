package store_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

var noon = time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)

func sample(id string, state task.State) task.Task {
	return task.Task{
		ID: id, Title: "Title " + id, Description: "Do it.", Goal: "Done.",
		Protected: []string{"a/b"}, State: state, Round: 1, Source: "lead", Updated: noon,
	}
}

func TestATaskThatTheLeadCreatedUnderItsOldNameHasTheSourceLead(t *testing.T) {
	s := store.Files(t.TempDir())
	in := sample("t1", task.Queued)
	in.Source = "main"
	if err := s.Create(in); err != nil {
		t.Fatal(err)
	}

	got, err := s.Task("t1")

	if err != nil || got.Source != "lead" {
		t.Fatalf("source %q, %v, want lead", got.Source, err)
	}
}

func TestCreateThenTaskReturnsTheSameTask(t *testing.T) {
	s := store.Files(t.TempDir())
	in := sample("t1", task.Queued)
	in.QueuedAt = in.Updated

	if err := s.Create(in); err != nil {
		t.Fatal(err)
	}
	got, err := s.Task("t1")

	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("got %+v, want %+v", got, in)
	}
}

func TestTheBranchTheTypeAndThePushURLSurviveASaveAndLoad(t *testing.T) {
	s := store.Files(t.TempDir())
	in := sample("t1", task.Working)
	in.Repo, in.Type, in.Branch = "some/repo", "fix", "fix/refuse-packaging-writes"
	in.PushURL = "git@example.com:o/r.git"
	in.Claim = task.Claim{Ref: "r1", Seq: 2}

	if err := s.Create(in); err != nil {
		t.Fatal(err)
	}
	got, err := s.Task("t1")

	if err != nil || !reflect.DeepEqual(got, in) {
		t.Fatalf("got %+v, %v, want %+v", got, err, in)
	}
}

func TestANoteAndAPushReportSurviveASaveAndLoad(t *testing.T) {
	s := store.Files(t.TempDir())
	in := sample("t1", task.Feedback)
	in.Note, in.Pushed = "Fixed.", "Opened https://github.com/o/r/pull/7"

	if err := s.Create(in); err != nil {
		t.Fatal(err)
	}
	got, err := s.Task("t1")

	if err != nil || !reflect.DeepEqual(got, in) {
		t.Fatalf("got %+v, %v, want %+v", got, err, in)
	}
}

func TestABlockAndAReasonSurviveASaveAndLoad(t *testing.T) {
	blocked := sample("t1", task.Review)
	blocked.Blocked = task.Block{Agent: "review-t1-1", Text: "Which branch?", Since: noon}
	escalated := sample("t2", task.Escalated)
	escalated.Before, escalated.Reason = task.Working, "The review failed three times."
	s := store.Files(t.TempDir())

	for _, in := range []task.Task{blocked, escalated} {
		if err := s.Create(in); err != nil {
			t.Fatal(err)
		}
		got, err := s.Task(in.ID)

		if err != nil || !reflect.DeepEqual(got, in) {
			t.Fatalf("got %+v, %v, want %+v", got, err, in)
		}
	}
}

func TestAGoneSessionSurvivesASaveAndLoadAsGone(t *testing.T) {
	home := t.TempDir()
	s := store.Files(home)
	in := sample("t1", task.Working)
	in.Gone = "worker-t1"
	if err := s.Create(in); err != nil {
		t.Fatal(err)
	}

	got, err := s.Task("t1")

	if err != nil || !reflect.DeepEqual(got, in) {
		t.Fatalf("got %+v, %v, want %+v", got, err, in)
	}
	raw, err := os.ReadFile(filepath.Join(home, "tasks", "t1", "state.json"))
	if err != nil || !strings.Contains(string(raw), `"gone": "worker-t1"`) {
		t.Fatalf("state.json %s, %v", raw, err)
	}
}

func TestAStateFileWithoutABlockAReasonOrAPushURLLoads(t *testing.T) {
	home := t.TempDir()
	s := store.Files(home)
	if err := s.Create(sample("t1", task.Working)); err != nil {
		t.Fatal(err)
	}
	old := `{"state": "working", "round": 1, "source": "lead", "updated": "2026-11-15T12:00:00Z"}`
	if err := os.WriteFile(filepath.Join(home, "tasks", "t1", "state.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := s.Task("t1")

	if err != nil || got.State != task.Working || got.Blocked != (task.Block{}) || got.Reason != "" || got.PushURL != "" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestAStateFileOmitsAnEmptyBlockAndReason(t *testing.T) {
	home := t.TempDir()
	if err := store.Files(home).Create(sample("t1", task.Working)); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(filepath.Join(home, "tasks", "t1", "state.json"))

	if err != nil || strings.Contains(string(raw), `"blocked"`) || strings.Contains(string(raw), `"reason"`) {
		t.Fatalf("state.json %s, %v", raw, err)
	}
}

func TestAQueuedTaskWithNoQueueTimeInItsStateFileGetsNoneFromASave(t *testing.T) {
	home := t.TempDir()
	s := store.Files(home)
	if err := s.Create(sample("t1", task.Queued)); err != nil {
		t.Fatal(err)
	}
	old := `{"state": "queued", "round": 0, "source": "lead", "updated": "2026-11-15T12:00:00Z"}`
	if err := os.WriteFile(filepath.Join(home, "tasks", "t1", "state.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}

	loaded, err := s.Task("t1")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save(loaded); err != nil {
		t.Fatal(err)
	}
	saved, err := s.Task("t1")

	if err != nil {
		t.Fatal(err)
	}
	if saved.State != task.Queued || !saved.QueuedAt.IsZero() {
		t.Fatalf("got %s queued at %s, want queued with no queue time", saved.State, saved.QueuedAt)
	}
}

func TestTaskReturnsErrNotFoundForAnUnknownID(t *testing.T) {
	s := store.Files(t.TempDir())

	_, err := s.Task("t9")

	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestSaveWritesTheNewStateAndTheNewDescription(t *testing.T) {
	s := store.Files(t.TempDir())
	in := sample("t1", task.Queued)
	if err := s.Create(in); err != nil {
		t.Fatal(err)
	}
	in.State, in.Round, in.Description = task.Feedback, 2, "Do it better."

	if err := s.Save(in); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Task("t1")

	if got.State != task.Feedback || got.Round != 2 || got.Description != "Do it better." {
		t.Fatalf("got %+v", got)
	}
}

func TestTasksReturnsTasksOrderedByNumber(t *testing.T) {
	s := store.Files(t.TempDir())
	for _, id := range []string{"t10", "t2", "t1"} {
		if err := s.Create(sample(id, task.Queued)); err != nil {
			t.Fatal(err)
		}
	}

	got, err := s.Tasks()

	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, tk := range got {
		ids = append(ids, tk.ID)
	}
	if !reflect.DeepEqual(ids, []string{"t1", "t2", "t10"}) {
		t.Fatalf("got %v", ids)
	}
}

func TestNextIDCountsUpAcrossAReopenedStore(t *testing.T) {
	dir := t.TempDir()
	first := store.Files(dir)
	a, _ := first.NextID()
	b, _ := first.NextID()

	c, err := store.Files(dir).NextID()

	if err != nil {
		t.Fatal(err)
	}
	if a != "t1" || b != "t2" || c != "t3" {
		t.Fatalf("got %s %s %s", a, b, c)
	}
}

func TestAddVerdictWritesAFileNamedByRoundAndResult(t *testing.T) {
	dir := t.TempDir()
	s := store.Files(dir)
	if err := s.Create(sample("t1", task.Review)); err != nil {
		t.Fatal(err)
	}

	if err := s.AddVerdict("t1", 2, false, "Tests fail."); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(dir, "tasks", "t1", "verdicts", "2-fail.md"))

	if err != nil || string(body) != "Tests fail." {
		t.Fatalf("got %q, %v", body, err)
	}
}

func TestAddVerdictReturnsErrNotFoundForAnUnknownTask(t *testing.T) {
	s := store.Files(t.TempDir())

	err := s.AddVerdict("t1", 1, true, "ok")

	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestUnreadReturnsOldestFirstAndMarkReadRemovesThem(t *testing.T) {
	s := store.Files(t.TempDir())
	late := store.Message{ID: "m1", From: "lead", To: "worker-t1", Body: "late\nline two", Created: noon.Add(time.Minute)}
	early := store.Message{ID: "m2", From: "lead", To: "worker-t1", Body: "early", Created: noon}
	for _, m := range []store.Message{late, early} {
		if err := s.Send(m); err != nil {
			t.Fatal(err)
		}
	}

	got, err := s.Unread("worker-t1")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []store.Message{early, late}) {
		t.Fatalf("got %+v", got)
	}
	if err := s.MarkRead("worker-t1", []string{"m2"}); err != nil {
		t.Fatal(err)
	}
	left, _ := s.Unread("worker-t1")

	if !reflect.DeepEqual(left, []store.Message{late}) {
		t.Fatalf("left %+v", left)
	}
}

func TestUnreadIsEmptyForAnAgentWithoutAnInbox(t *testing.T) {
	s := store.Files(t.TempDir())

	got, err := s.Unread("lead")

	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestWriteStatusWritesStatusFile(t *testing.T) {
	dir := t.TempDir()
	s := store.Files(dir)

	if err := s.WriteStatus("# Status\n"); err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(filepath.Join(dir, "status.md"))

	if string(body) != "# Status\n" {
		t.Fatalf("got %q", body)
	}
}

func TestRenderStatusListsAnEscalatedTaskBeforeALowerNumberedQueuedTask(t *testing.T) {
	tasks := []task.Task{sample("t1", task.Queued), sample("t2", task.Escalated)}

	out := store.RenderStatus(tasks)

	if strings.Index(out, "t2") > strings.Index(out, "t1") {
		t.Fatalf("t2 should come first:\n%s", out)
	}
}

// statusOrder returns the task ids in the order that RenderStatus lists them.
func statusOrder(tasks []task.Task) []string {
	var ids []string
	for _, line := range strings.Split(store.RenderStatus(tasks), "\n")[4:] {
		if f := strings.Split(line, "|"); len(f) > 2 {
			ids = append(ids, strings.TrimSpace(f[1]))
		}
	}
	return ids
}

func updatedAt(id string, state task.State, at time.Time) task.Task {
	tk := sample(id, state)
	tk.Updated = at
	return tk
}

func TestRenderStatusListsTheNewestChangeFirst(t *testing.T) {
	got := statusOrder([]task.Task{
		updatedAt("t1", task.Queued, noon.Add(time.Hour)),
		updatedAt("t2", task.Queued, noon),
		updatedAt("t3", task.Queued, noon.Add(2*time.Hour)),
	})

	if want := []string{"t3", "t1", "t2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestRenderStatusListsEscalatedTasksAboveNewerTasksAndSortsEachGroupByChange(t *testing.T) {
	got := statusOrder([]task.Task{
		updatedAt("t1", task.Queued, noon.Add(5*time.Hour)),
		updatedAt("t2", task.Escalated, noon),
		updatedAt("t3", task.Queued, noon.Add(4*time.Hour)),
		updatedAt("t4", task.Escalated, noon.Add(time.Hour)),
	})

	if want := []string{"t4", "t2", "t1", "t3"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestRenderStatusListsATaskWithAZeroTimeLast(t *testing.T) {
	got := statusOrder([]task.Task{
		updatedAt("t9", task.Queued, time.Time{}),
		updatedAt("t1", task.Queued, noon),
		updatedAt("t8", task.Escalated, time.Time{}),
		updatedAt("t2", task.Escalated, noon),
	})

	if want := []string{"t2", "t8", "t1", "t9"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestRenderStatusListsTheHigherIdFirstWhenTimesAreEqual(t *testing.T) {
	got := statusOrder([]task.Task{
		updatedAt("t2", task.Queued, noon),
		updatedAt("t10", task.Queued, noon),
		updatedAt("t1", task.Queued, time.Time{}),
		updatedAt("t3", task.Queued, time.Time{}),
	})

	if want := []string{"t10", "t2", "t3", "t1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestRenderStatusShowsTheLocalTimeAndNamesTheZoneInTheHeader(t *testing.T) {
	saved := time.Local
	time.Local = time.FixedZone("CET", 3600)
	t.Cleanup(func() { time.Local = saved })

	out := store.RenderStatus([]task.Task{updatedAt("t1", task.Queued, noon)})

	if !strings.Contains(out, "Last change (CET) |") || !strings.Contains(out, "| 2026-11-15 13:00 |") {
		t.Fatalf("want local time and zone:\n%s", out)
	}
}

func TestRenderStatusNamesTheWorkerAndReviewerOfATaskInReview(t *testing.T) {
	tk := sample("t3", task.Review)
	tk.Round = 2

	out := store.RenderStatus([]task.Task{tk})

	if !strings.Contains(out, "worker-t3, review-t3-2") {
		t.Fatalf("agents missing:\n%s", out)
	}
}

func TestRenderStatusNamesOnlyTheWorkerOfATaskThatWaitsForAPush(t *testing.T) {
	tk := sample("t3", task.Review)
	tk.Round = 2
	tk.Pushing = true

	out := store.RenderStatus([]task.Task{tk})

	if !strings.Contains(out, "| worker-t3 |") || strings.Contains(out, "review-t3-2") {
		t.Fatalf("want only the worker:\n%s", out)
	}
}

func TestRenderStatusShowsTheModelsThatATaskSets(t *testing.T) {
	tk := sample("t3", task.Working)
	tk.Model, tk.ReviewerModel = "opus", "haiku"

	out := store.RenderStatus([]task.Task{tk})

	if !strings.Contains(out, "worker-t3 (worker model opus, reviewer model haiku)") {
		t.Fatalf("models missing:\n%s", out)
	}
}

func TestRenderStatusMarksATaskWithUnsandboxedCommands(t *testing.T) {
	tk := sample("t3", task.Working)
	tk.Model = "opus"
	tk.UnsandboxedCommands = []string{"make test"}

	out := store.RenderStatus([]task.Task{tk})

	if !strings.Contains(out, "worker-t3 (worker model opus) (unsandboxed commands)") {
		t.Fatalf("mark missing:\n%s", out)
	}
}

func TestRenderStatusShowsADashForAgentsOfAQueuedTask(t *testing.T) {
	out := store.RenderStatus([]task.Task{sample("t1", task.Queued)})

	if !strings.Contains(out, "| 1 | - | 2026") {
		t.Fatalf("want a dash in the agents column:\n%s", out)
	}
}

func TestTasksSkipsAnEmptyFolderAndTemporaryFolders(t *testing.T) {
	dir := t.TempDir()
	s := store.Files(dir)
	if err := s.Create(sample("t2", task.Queued)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"t1", ".tmp-123"} {
		if err := os.MkdirAll(filepath.Join(dir, "tasks", name), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	got, err := s.Tasks()

	if err != nil || len(got) != 1 || got[0].ID != "t2" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestTaskReturnsErrNotFoundForAnEmptyFolder(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "tasks", "t1"), 0o700); err != nil {
		t.Fatal(err)
	}

	_, err := store.Files(dir).Task("t1")

	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestCreateLeavesNoTemporaryFolderBehind(t *testing.T) {
	dir := t.TempDir()

	if err := store.Files(dir).Create(sample("t1", task.Queued)); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "tasks"))

	if len(entries) != 1 || entries[0].Name() != "t1" {
		t.Fatalf("got %v", entries)
	}
}

func TestTaskFileNamesTheSavedTaskMarkdown(t *testing.T) {
	dir := t.TempDir()
	s := store.Files(dir)
	tk := sample("t1", task.Queued)
	if err := s.Create(tk); err != nil {
		t.Fatal(err)
	}

	path, err := s.TaskFile("t1")
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)

	if want := filepath.Join(dir, "tasks", "t1", "task.md"); path != want {
		t.Errorf("path = %q, want %q", path, want)
	}
	if err != nil || string(got) != tk.Markdown() {
		t.Errorf("file = %q, %v", got, err)
	}
}

func TestSharedFilesListsTheFilesOfTheSharedFolderByName(t *testing.T) {
	dir := t.TempDir()
	shared := filepath.Join(dir, "tasks", "t2", "shared")
	err := os.MkdirAll(filepath.Join(shared, "sub"), 0o700)
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"b.md": "bb", "a.md": "a", ".tmp-x": "half"} {
		err := os.WriteFile(filepath.Join(shared, name), []byte(body), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name, id string
		want     []store.SharedFile
	}{
		{name: "missing folder", id: "t1", want: nil},
		{name: "files, a temporary file and a subfolder", id: "t2", want: []store.SharedFile{
			{Name: "a.md", Path: filepath.Join(shared, "a.md"), Size: 1},
			{Name: "b.md", Path: filepath.Join(shared, "b.md"), Size: 2},
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := store.Files(dir).SharedFiles(tc.id)
			if err != nil {
				t.Fatalf("SharedFiles: %s", err)
			}

			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("files = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestTaskFileRejectsABadID(t *testing.T) {
	_, err := store.Files(t.TempDir()).TaskFile("../x")

	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestSaveLeavesNoTemporaryFileBehind(t *testing.T) {
	dir := t.TempDir()
	s := store.Files(dir)
	tk := sample("t1", task.Queued)
	if err := s.Create(tk); err != nil {
		t.Fatal(err)
	}
	tk.Goal = "Better."

	if err := s.Save(tk); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "tasks", "t1"))
	data, err := os.ReadFile(filepath.Join(dir, "tasks", "t1", "task.md"))

	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			t.Errorf("temporary file %s remains", e.Name())
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	if parsed, err := task.Parse(string(data)); err != nil || parsed.Goal != "Better." {
		t.Errorf("parsed %+v, %v", parsed, err)
	}
}

func TestStateFilesAreReadableOnlyByTheOwner(t *testing.T) {
	dir := t.TempDir()
	s := store.Files(dir)
	if err := s.Create(sample("t1", task.Queued)); err != nil {
		t.Fatal(err)
	}
	if err := s.Send(store.Message{ID: "m1", From: "lead", To: "lead", Body: "x", Created: noon}); err != nil {
		t.Fatal(err)
	}
	if err := s.WriteStatus("x"); err != nil {
		t.Fatal(err)
	}
	if err := s.WriteStatusJSON([]byte("{}")); err != nil {
		t.Fatal(err)
	}

	for path, want := range map[string]os.FileMode{
		"tasks/t1/task.md":    0o600,
		"tasks/t1/state.json": 0o600,
		"inbox/lead/m1.md":    0o600,
		"status.md":           0o600,
		"status.json":         0o600,
		"tasks/t1":            0o700,
		"inbox/lead":          0o700,
	} {
		info, err := os.Stat(filepath.Join(dir, path))
		if err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: mode %v, %v, want %v", path, info.Mode().Perm(), err, want)
		}
	}
}

func TestSendFailsWhenTheMessageIDExistsUnreadOrRead(t *testing.T) {
	s := store.Files(t.TempDir())
	m := store.Message{ID: "m1", From: "lead", To: "w", Body: "x", Created: noon}
	if err := s.Send(m); err != nil {
		t.Fatal(err)
	}
	unread := s.Send(m)
	if err := s.MarkRead("w", []string{"m1"}); err != nil {
		t.Fatal(err)
	}

	read := s.Send(m)

	if unread == nil || read == nil {
		t.Fatalf("want errors, got %v and %v", unread, read)
	}
}

func TestSendFailsWhenFromHoldsANewline(t *testing.T) {
	s := store.Files(t.TempDir())

	err := s.Send(store.Message{ID: "m1", From: "a\nb", To: "w", Body: "x", Created: noon})

	if err == nil {
		t.Fatal("want an error")
	}
}

func TestSendFailsWhenToHoldsANewline(t *testing.T) {
	s := store.Files(t.TempDir())

	err := s.Send(store.Message{ID: "m1", From: "a", To: "w\nx", Body: "x", Created: noon})

	if err == nil {
		t.Fatal("want an error")
	}
}

func TestMarkUnreadBringsAReadMessageBack(t *testing.T) {
	s := store.Files(t.TempDir())
	err := s.Send(store.Message{ID: "m1", From: "lead", To: "w", Body: "one", Created: time.Unix(1, 0)})
	if err != nil {
		t.Fatalf("Send: %s", err)
	}
	err = s.MarkRead("w", []string{"m1"})
	if err != nil {
		t.Fatalf("MarkRead: %s", err)
	}

	err = s.MarkUnread("w", []string{"m1", "m9"})

	if err != nil {
		t.Fatalf("MarkUnread: %s", err)
	}
	got, err := s.Unread("w")
	if err != nil || len(got) != 1 || got[0].ID != "m1" {
		t.Fatalf("unread %+v, err %v", got, err)
	}
}

func TestMarkReadIgnoresAnUnknownMessageID(t *testing.T) {
	s := store.Files(t.TempDir())

	err := s.MarkRead("w", []string{"m9"})

	if err != nil {
		t.Fatal(err)
	}
}

func TestCreateFailsForAnExistingID(t *testing.T) {
	s := store.Files(t.TempDir())
	if err := s.Create(sample("t1", task.Queued)); err != nil {
		t.Fatal(err)
	}

	err := s.Create(sample("t1", task.Queued))

	if err == nil {
		t.Fatal("want an error")
	}
}

func TestCreateFailsForAnInvalidID(t *testing.T) {
	s := store.Files(t.TempDir())

	err := s.Create(sample("../x", task.Queued))

	if err == nil {
		t.Fatal("want an error")
	}
}

func TestTaskReturnsErrNotFoundForAnInvalidID(t *testing.T) {
	s := store.Files(t.TempDir())

	_, err := s.Task("../x")

	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestCreateRefusesATaskThatDoesNotParseBackAndKeepsTheOthers(t *testing.T) {
	s := store.Files(t.TempDir())
	if err := s.Create(sample("t1", task.Queued)); err != nil {
		t.Fatal(err)
	}
	bad := sample("t2", task.Queued)
	bad.Description = "Do it.\n## Repo\nelsewhere"

	err := s.Create(bad)
	got, listErr := s.Tasks()

	if err == nil || listErr != nil || len(got) != 1 || got[0].ID != "t1" {
		t.Fatalf("err %v, list %+v, %v", err, got, listErr)
	}
}

func TestSaveRefusesATaskThatDoesNotParseBackAndWritesNothing(t *testing.T) {
	s := store.Files(t.TempDir())
	in := sample("t1", task.Queued)
	if err := s.Create(in); err != nil {
		t.Fatal(err)
	}
	in.Description = "Do it.\n## Repo\nelsewhere"

	err := s.Save(in)
	got, _ := s.Task("t1")

	if err == nil || got.Description != "Do it." {
		t.Fatalf("err %v, got %+v", err, got)
	}
}

func TestSaveTrimsBlankSpaceAroundFieldsAndDropsBlankProtectedEntries(t *testing.T) {
	s := store.Files(t.TempDir())
	in := sample("t1", task.Queued)
	in.Goal = "\n\n  Done.\n\n"
	in.Protected = []string{" a/b ", "", "  "}
	if err := s.Create(in); err != nil {
		t.Fatal(err)
	}

	got, err := s.Task("t1")

	if err != nil || got.Goal != "Done." || !reflect.DeepEqual(got.Protected, []string{"a/b"}) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestSaveKeepsAWorkersProgressForTheNextRead(t *testing.T) {
	s := store.Files(t.TempDir())
	in := sample("t1", task.Working)
	if err := s.Create(in); err != nil {
		t.Fatal(err)
	}
	in.Progress = "tests written"

	if err := s.Save(in); err != nil {
		t.Fatal(err)
	}
	got, err := s.Task("t1")

	if err != nil {
		t.Fatal(err)
	}
	if got.Progress != "tests written" {
		t.Fatalf("got progress %q", got.Progress)
	}
}

func TestSaveKeepsATasksWorkspaceForTheNextRead(t *testing.T) {
	s := store.Files(t.TempDir())
	in := sample("t1", task.Working)
	if err := s.Create(in); err != nil {
		t.Fatal(err)
	}
	in.Dir = "/work/t1"

	if err := s.Save(in); err != nil {
		t.Fatal(err)
	}
	got, err := s.Task("t1")

	if err != nil {
		t.Fatal(err)
	}
	if got.Dir != "/work/t1" {
		t.Fatalf("got dir %q", got.Dir)
	}
}

func TestVerdictsReturnsTheVerdictsOrderedByRound(t *testing.T) {
	s := store.Files(t.TempDir())
	if err := s.Create(sample("t1", task.Review)); err != nil {
		t.Fatal(err)
	}
	if err := s.AddVerdict("t1", 2, true, "good"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddVerdict("t1", 1, false, "bad"); err != nil {
		t.Fatal(err)
	}

	got, err := s.Verdicts("t1")

	want := []store.Verdict{{Round: 1, Pass: false, Body: "bad"}, {Round: 2, Pass: true, Body: "good"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestVerdictsIsEmptyForATaskWithoutVerdicts(t *testing.T) {
	s := store.Files(t.TempDir())
	if err := s.Create(sample("t1", task.Review)); err != nil {
		t.Fatal(err)
	}

	got, err := s.Verdicts("t1")

	if err != nil || len(got) != 0 {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestVerdictsReturnsErrNotFoundForAnUnknownTask(t *testing.T) {
	_, err := store.Files(t.TempDir()).Verdicts("t9")

	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestTaskKeepsTheStateBeforeAnEscalation(t *testing.T) {
	s := store.Files(t.TempDir())
	in := sample("t1", task.Escalated)
	in.Before = task.Feedback

	if err := s.Create(in); err != nil {
		t.Fatal(err)
	}
	got, err := s.Task("t1")

	if err != nil {
		t.Fatal(err)
	}
	if got.Before != task.Feedback {
		t.Fatalf("got %+v", got)
	}
}

func TestTaskKeepsTheArchivedFlag(t *testing.T) {
	s := store.Files(t.TempDir())
	in := sample("t1", task.Done)
	in.Archived = true
	if err := s.Create(in); err != nil {
		t.Fatal(err)
	}

	got, err := s.Task("t1")

	if err != nil || !got.Archived || got.State != task.Done {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestTasksKeepsAnArchivedTaskUntilTheStoreSavesIt(t *testing.T) {
	dir := t.TempDir()
	s := store.Files(dir)
	in := sample("t1", task.Done)

	err := s.Create(in)
	if err != nil {
		t.Fatalf("Create: %s", err)
	}
	in.Archived = true
	err = s.Save(in)
	if err != nil {
		t.Fatalf("Save: %s", err)
	}
	_, err = s.Tasks()
	if err != nil {
		t.Fatalf("Tasks: %s", err)
	}
	changed := in
	changed.Progress = "changed on disk"
	saveAsAnotherProgram(t, dir, changed)

	kept, err := s.Tasks()
	if err != nil {
		t.Fatalf("Tasks: %s", err)
	}
	want := []task.Task{in}
	same := reflect.DeepEqual(want, kept)
	if !same {
		t.Fatalf("got %+v, want %+v", kept, want)
	}

	in.Progress = "saved"
	err = s.Save(in)
	if err != nil {
		t.Fatalf("Save: %s", err)
	}

	saved, err := s.Tasks()
	if err != nil {
		t.Fatalf("Tasks: %s", err)
	}
	want = []task.Task{in}
	same = reflect.DeepEqual(want, saved)
	if !same {
		t.Fatalf("got %+v, want %+v", saved, want)
	}
}

// saveAsAnotherProgram changes the task's files in dir through a second store, which the first store does not see.
func saveAsAnotherProgram(t *testing.T, dir string, changed task.Task) {
	t.Helper()
	other := store.Files(dir)
	err := other.Save(changed)
	if err != nil {
		t.Fatalf("Save: %s", err)
	}
}

func TestTasksReadsATaskThatIsNotArchivedFromDiskAtEachCall(t *testing.T) {
	dir := t.TempDir()
	s := store.Files(dir)
	in := sample("t1", task.Done)

	err := s.Create(in)
	if err != nil {
		t.Fatalf("Create: %s", err)
	}
	_, err = s.Tasks()
	if err != nil {
		t.Fatalf("Tasks: %s", err)
	}
	in.Progress = "changed on disk"
	saveAsAnotherProgram(t, dir, in)

	got, err := s.Tasks()
	if err != nil {
		t.Fatalf("Tasks: %s", err)
	}
	want := []task.Task{in}
	same := reflect.DeepEqual(want, got)
	if !same {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestTheQueueNoteSurvivesASaveAndLoad(t *testing.T) {
	s := store.Files(t.TempDir())
	want := store.QueueNote{Sent: true, First: "t3", Blocked: []string{"t1", "t2"}}

	err := s.SaveQueueNote(want)

	if err != nil {
		t.Fatalf("SaveQueueNote: %s", err)
	}
	got, err := s.QueueNote()
	if err != nil {
		t.Fatalf("QueueNote: %s", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestAMissingQueueNoteIsTheZeroValue(t *testing.T) {
	s := store.Files(t.TempDir())

	got, err := s.QueueNote()

	if err != nil || !reflect.DeepEqual(got, store.QueueNote{}) {
		t.Fatalf("got %+v, %v, want the zero value", got, err)
	}
}

func TestRenderStatusLeavesOutAnArchivedTask(t *testing.T) {
	gone := sample("t1", task.Done)
	gone.Archived = true

	out := store.RenderStatus([]task.Task{gone, sample("t2", task.Queued)})

	if strings.Contains(out, "t1") || !strings.Contains(out, "t2") {
		t.Fatalf("got:\n%s", out)
	}
}
