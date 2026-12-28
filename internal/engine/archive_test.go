package engine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

func TestTaskArchiveKeepsTheStateAndLeavesTheWorkspaceAlone(t *testing.T) {
	for _, state := range []task.State{task.Done, task.Cancelled} {
		v := newEnv(t)
		v.seed(t, state, 1)

		mustOK(t, v.run("lead", "", "task archive", "", "t1"))

		tk := v.state(t, "t1")
		if !tk.Archived || tk.State != state || tk.Dir != "/work/t1" || len(v.ws.removed) != 0 || len(v.l.stopped) != 0 {
			t.Fatalf("got %+v removed %v stopped %v", tk, v.ws.removed, v.l.stopped)
		}
	}
}

func TestTaskArchiveIsForTheOperatorAndTheLead(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Done, 1)

	for _, arg := range []string{"t1", "--done"} {
		mustFail(t, v.run("worker-t1", "t1", "task archive", "", arg), "task archive")
	}
	mustOK(t, v.run("", "", "task archive", "", "t1"))
}

// seedAll stores the tasks and gives each the title, description and goal that the store needs.
func (v env) seedAll(t *testing.T, tasks ...task.Task) {
	t.Helper()
	for _, tk := range tasks {
		tk.Title, tk.Description, tk.Goal, tk.Source = "Title", "Do it.", "Done.", "lead"
		if err := v.st.Create(tk); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTaskArchiveDoneArchivesEveryDoneAndCancelledTaskAndKeepsItsTime(t *testing.T) {
	v := newEnv(t)
	then := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	v.seedAll(t,
		task.Task{ID: "t1", State: task.Done, Updated: then},
		task.Task{ID: "t2", State: task.Approved, Updated: then},
		task.Task{ID: "t3", State: task.Cancelled, Updated: then},
		task.Task{ID: "t4", State: task.Done, Updated: then, Archived: true},
	)

	a := v.run("lead", "", "task archive", "", "--done")

	mustOK(t, a)
	if a.Text != "Archived t1, t3." {
		t.Fatalf("reply %q", a.Text)
	}
	for id, state := range map[string]task.State{"t1": task.Done, "t3": task.Cancelled} {
		if tk := v.state(t, id); !tk.Archived || tk.State != state || !tk.Updated.Equal(then) {
			t.Errorf("got %+v", tk)
		}
	}
	if v.state(t, "t2").Archived {
		t.Error("the approved task was archived")
	}
	v.statusShows(t, "t2", "approved")
	if s := v.status(t); strings.Contains(s, "| t1 |") || strings.Contains(s, "| t3 |") {
		t.Errorf("status.md still lists an archived task:\n%s", s)
	}
}

func TestTaskArchiveDoneWithNothingToArchiveSucceeds(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Approved, 1)

	a := v.run("lead", "", "task archive", "", "--done")

	mustOK(t, a)
	if a.Text != "No done or cancelled task to archive." {
		t.Fatalf("reply %q", a.Text)
	}
}

func TestTaskArchiveDoneStopsAtAFailedSaveAndShowsTheTasksItSaved(t *testing.T) {
	v := newEnv(t)
	v.seedAll(t, task.Task{ID: "t1", State: task.Done}, task.Task{ID: "t2", State: task.Done})
	locked := filepath.Join(v.home, "tasks", "t2")
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })

	mustFail(t, v.run("lead", "", "task archive", "", "--done"), "permission denied")

	if s := v.status(t); strings.Contains(s, "| t1 |") || !strings.Contains(s, "| t2 |") {
		t.Fatalf("status.md:\n%s", s)
	}
}

// A time of 0 turns the archive off for its state. A zero Updated says that the age is unknown, and such a task counts as old.
func TestTickArchivesADoneOrCancelledTaskThatEndedItsArchiveTimeAgo(t *testing.T) {
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	const day = 24 * time.Hour
	for _, c := range []struct {
		name            string
		after           time.Duration
		cancelledAfter  time.Duration
		state           task.State
		updated         time.Time
		wantArchivedFor time.Duration // 0 means that the task stays.
	}{
		{"done for a day", day, time.Hour, task.Done, now.Add(-day), day},
		{"done for less than a day", day, time.Hour, task.Done, now.Add(-23 * time.Hour), 0},
		{"cancelled for an hour", day, time.Hour, task.Cancelled, now.Add(-time.Hour), time.Hour},
		{"cancelled for less than an hour", day, time.Hour, task.Cancelled, now.Add(-59 * time.Minute), 0},
		{"done at an unknown time", day, time.Hour, task.Done, time.Time{}, day},
		{"approved", day, time.Hour, task.Approved, now.Add(-25 * time.Hour), 0},
		{"done with archive_after off", 0, time.Hour, task.Done, now.Add(-25 * time.Hour), 0},
		{"cancelled with archive_after off", 0, time.Hour, task.Cancelled, now.Add(-time.Hour), time.Hour},
		{"cancelled with archive_cancelled_after off", day, 0, task.Cancelled, now.Add(-25 * time.Hour), 0},
		{"done with archive_cancelled_after off", day, 0, task.Done, now.Add(-day), day},
		{"cancelled with a shorter archive_after", time.Minute, time.Hour, task.Cancelled, now.Add(-time.Minute), time.Minute},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := newEnv(t)
			cfg := config.Config{ReviewRounds: 3, MaxWorkers: 2, ResendMinutes: 5, ArchiveAfter: c.after, ArchiveCancelledAfter: c.cancelledAfter}
			v.e = engine.New(v.st, v.l, v.ch, v.ws, cfg, v.clock)
			var log strings.Builder
			v.e.SetLog(&log)
			v.clock.now = now
			v.seedAll(t, task.Task{ID: "t1", State: c.state, Updated: c.updated})

			v.tick(t)

			want := c.wantArchivedFor != 0
			if got := v.state(t, "t1"); got.Archived != want || !got.Updated.Equal(c.updated) {
				t.Fatalf("got %+v", got)
			}
			if line := "archived task t1 after " + c.wantArchivedFor.String(); want && !strings.Contains(log.String(), line) {
				t.Errorf("want %q in the log:\n%s", line, log.String())
			}
			if want && strings.Contains(v.status(t), "| t1 |") {
				t.Errorf("status.md still lists t1:\n%s", v.status(t))
			}
		})
	}
}

func TestTaskArchiveRefusesEveryOtherStateAndNamesIt(t *testing.T) {
	for _, state := range []task.State{task.New, task.Queued, task.Working, task.Review, task.Feedback, task.Approved, task.Escalated} {
		v := newEnv(t)
		v.seed(t, state, 0)

		mustFail(t, v.run("lead", "", "task archive", "", "t1"), string(state))

		if v.state(t, "t1").Archived {
			t.Fatalf("task in %s was archived", state)
		}
	}
}

func TestTaskArchiveOfAnArchivedTaskFails(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Done, 1)
	mustOK(t, v.run("lead", "", "task archive", "", "t1"))

	mustFail(t, v.run("lead", "", "task archive", "", "t1"), "already archived")
}

func TestStatusLeavesOutAnArchivedTask(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Cancelled, 0)

	mustOK(t, v.run("lead", "", "task archive", "", "t1"))

	if strings.Contains(v.status(t), "t1") {
		t.Fatalf("status.md still lists t1:\n%s", v.status(t))
	}
}

func TestTaskListHidesArchivedTasksUnlessAsked(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Cancelled, 0)
	mustOK(t, v.run("lead", "", "task archive", "", "t1"))

	if a := v.run("lead", "", "task list", ""); !a.OK || strings.Contains(a.Text, "t1") {
		t.Fatalf("default list: %+v", a)
	}
	if a := v.run("lead", "", "task list", "", "--archived"); !a.OK || !strings.Contains(a.Text, "t1\tcancelled") {
		t.Fatalf("archived list: %+v", a)
	}
}

func TestTaskListArchivedLeavesOutTasksThatAreNotArchived(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Queued, 0)

	if a := v.run("lead", "", "task list", "", "--archived"); !a.OK || a.Text != "" {
		t.Fatalf("got %+v", a)
	}
}

func TestTaskShowWorksForAnArchivedTaskAndSaysSo(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Done, 1)
	mustOK(t, v.run("lead", "", "task archive", "", "t1"))

	a := v.run("lead", "", "task show", "", "t1")

	if !a.OK || !strings.Contains(a.Text, "State: done") || !strings.Contains(a.Text, "Archived: yes") {
		t.Fatalf("got %+v", a)
	}
}

func TestTaskShowOfAnUnarchivedTaskDoesNotSayArchived(t *testing.T) {
	v := newEnv(t)
	v.seed(t, task.Done, 1)

	if a := v.run("lead", "", "task show", "", "t1"); strings.Contains(a.Text, "Archived") {
		t.Fatalf("got %+v", a)
	}
}

func TestNewTasksNeverReuseTheIdOfAnArchivedTask(t *testing.T) {
	v := newEnv(t)
	first := v.run("lead", "", "task new", taskFile)
	mustOK(t, first)
	id := strings.TrimSpace(first.Text)
	mustOK(t, v.run("lead", "", "task cancel", "", id))
	mustOK(t, v.run("lead", "", "task archive", "", id))

	second := v.run("lead", "", "task new", taskFile)

	mustOK(t, second)
	if strings.TrimSpace(second.Text) == id {
		t.Fatalf("id %s was reused", id)
	}
}
