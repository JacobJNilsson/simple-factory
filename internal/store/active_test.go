package store_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// Active counts a task by its state.json alone, so a damaged state.json counts as active and never lowers the count.
func TestActiveListsTheActiveTasksByTheirStateFiles(t *testing.T) {
	dir := t.TempDir()
	s := store.Files(dir)
	states := []task.State{task.New, task.Queued, task.Working, task.Review, task.Feedback, task.Held, task.Approved, task.Done, task.Escalated, task.Cancelled}
	for i, state := range states {
		if err := s.Create(sample(fmt.Sprintf("t%d", i+1), state)); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"t11", "t12", "t13"} {
		if err := s.Create(sample(id, task.Working)); err != nil {
			t.Fatal(err)
		}
	}
	tasks := filepath.Join(dir, "tasks")
	if err := os.Remove(filepath.Join(tasks, "t11", "state.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tasks, "t12", "state.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tasks, "t13", "task.md"), []byte("no task"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := store.Active(dir)

	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"t3", "t4", "t5", "t12", "t13"}; !slices.Equal(got, want) {
		t.Errorf("Active = %v, want %v", got, want)
	}
}

// A blocked reviewer keeps the slot of its task, so only the slot wait, the blocked worker, the push wait and the gone session leave a task out.
func TestActiveLeavesOutATaskThatHoldsNoSlot(t *testing.T) {
	dir := t.TempDir()
	s := store.Files(dir)
	waiter := sample("t1", task.Working)
	waiter.SlotWait = noon
	blockedWorker := sample("t3", task.Working)
	blockedWorker.Blocked = task.Block{Agent: "worker-t3", Text: "Which branch?", Since: noon, Worker: true}
	blockedReviewer := sample("t4", task.Review)
	blockedReviewer.Blocked = task.Block{Agent: "review-t4-1", Text: "Which branch?", Since: noon}
	pushing := sample("t5", task.Review)
	pushing.Pushing = true
	gone := sample("t6", task.Working)
	gone.Gone = "worker-t6"
	claimed := sample("t7", task.Working)
	claimed.Claim = task.Claim{Ref: "r1"}
	for _, tk := range []task.Task{waiter, sample("t2", task.Working), blockedWorker, blockedReviewer, pushing, gone, claimed} {
		if err := s.Create(tk); err != nil {
			t.Fatal(err)
		}
	}

	got, err := store.Active(dir)

	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"t2", "t4"}; !slices.Equal(got, want) {
		t.Errorf("Active = %v, want %v", got, want)
	}
}

func TestActiveFailsWhenItCannotReadTheTasksFolder(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tasks"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := store.Active(dir); err == nil {
		t.Error("want an error for a tasks file that is no folder")
	}
}

func TestActiveGivesNoTasksWithoutATasksFolder(t *testing.T) {
	got, err := store.Active(t.TempDir())

	if err != nil || len(got) != 0 {
		t.Errorf("Active = %v, %v, want no tasks", got, err)
	}
}
