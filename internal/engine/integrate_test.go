package engine_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/safegit"
	"github.com/JacobJNilsson/simple-factory/internal/task"
	"github.com/JacobJNilsson/simple-factory/internal/workspace"
)

// approvedRepoTask runs a repo task through a passed review and a push, so it waits for the lead.
func (v env) approvedRepoTask(t *testing.T) {
	t.Helper()
	v.firstReview(t)
	mustOK(t, v.run("review-t1-1", "t1", "verdict pass", "Good."))
	mustOK(t, v.run("worker-t1", "t1", "report pushed", "Pushed."))
	v.inbox(t, "lead")
}

func TestIntegrateRunsTheGitStepsAndCompletesTheTask(t *testing.T) {
	v := newEnv(t)
	v.approvedRepoTask(t)

	mustOK(t, v.run("lead", "", "task integrate", "", "t1"))

	if !slices.Equal(v.ws.integrated, []string{"t1"}) || v.state(t, "t1").State != task.Done {
		t.Errorf("integrated %v, state %s", v.ws.integrated, v.state(t, "t1").State)
	}
}

func TestIntegrateRefusesInANoMergeRepoAndNamesTheBranch(t *testing.T) {
	v := newEnv(t)
	v.e.SetRepoConfig(func(string) (config.Config, error) { return config.Config{NoMerge: true}, nil })
	v.approvedRepoTask(t)

	a := v.run("lead", "", "task integrate", "", "t1")

	mustFail(t, a, "Leave branch feat/t1-title for the operator")
	if len(v.ws.integrated) != 0 || v.state(t, "t1").State != task.Approved {
		t.Errorf("integrated %v, state %s", v.ws.integrated, v.state(t, "t1").State)
	}
}

func TestIntegrateRefusesWhenTheRepoConfigCannotBeRead(t *testing.T) {
	v := newEnv(t)
	v.e.SetRepoConfig(func(string) (config.Config, error) { return config.Config{}, errors.New("bad file") })
	v.approvedRepoTask(t)

	a := v.run("lead", "", "task integrate", "", "t1")

	mustFail(t, a, "bad file")
	if len(v.ws.integrated) != 0 {
		t.Errorf("integrated %v", v.ws.integrated)
	}
}

func TestAnIntegrationThatSfyCannotCheckEscalatesAndAResumeReturnsToApproved(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		reason string
	}{
		{"git link mismatch", &workspace.IntegrateError{Step: "check for uncommitted work", Reason: &safegit.GitFileError{Dir: "/work/t1"}}, mismatchReason},
		{"no push URL", &workspace.NoPushURLError{Task: "t1"}, "Task t1 has no recorded push URL. Ask the operator for the URL, run sfy task remote t1 <url>, then run sfy task resume t1."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newEnv(t)
			v.ws.integrateErr = tt.err
			v.approvedRepoTask(t)

			mustFail(t, v.run("lead", "", "task integrate", "", "t1"), tt.reason)

			if tk := v.state(t, "t1"); tk.State != task.Escalated || tk.Reason != tt.reason {
				t.Fatalf("state %s with reason %q, want escalated with %q", tk.State, tk.Reason, tt.reason)
			}
			mustOK(t, v.run("", "", "task resume", "", "t1"))
			if got := v.state(t, "t1").State; got != task.Approved {
				t.Errorf("state after the resume = %s, want approved", got)
			}
		})
	}
}

func TestAFailedIntegrationLeavesTheTaskApproved(t *testing.T) {
	v := newEnv(t)
	v.ws.integrateErr = errors.New("rebase conflict")
	v.approvedRepoTask(t)

	mustFail(t, v.run("lead", "", "task integrate", "", "t1"), "rebase conflict")

	if v.state(t, "t1").State != task.Approved {
		t.Errorf("state = %s", v.state(t, "t1").State)
	}
}

func TestIntegrateNeedsAnApprovedTaskWithARepo(t *testing.T) {
	noRepo := newEnv(t)
	noRepo.seed(t, task.Approved, 1)
	working := newEnv(t)
	working.seedRepo(t, task.Working, 1)

	mustFail(t, noRepo.run("lead", "", "task integrate", "", "t1"), "no repo")
	mustFail(t, working.run("lead", "", "task integrate", "", "t1"), "approved")
}

// TestThePushNoteIgnoresDraftPR checks that the push note never asks for a draft PR.
// A config file that sets draft_pr gets one warning line in the log instead.
func TestThePushNoteIgnoresDraftPR(t *testing.T) {
	off, on := false, true
	cases := []struct {
		name     string
		cfg      func(string) (config.Config, error)
		warnings int
	}{
		{"default", nil, 0},
		{"false", func(string) (config.Config, error) { return config.Config{DraftPR: &off}, nil }, 1},
		{"true", func(string) (config.Config, error) { return config.Config{DraftPR: &on}, nil }, 1},
		{"unreadable", func(string) (config.Config, error) { return config.Config{}, errors.New("bad file") }, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := newEnv(t)
			if c.cfg != nil {
				v.e.SetRepoConfig(c.cfg)
			}
			lines := v.logLines()
			v.firstReview(t)

			mustOK(t, v.run("review-t1-1", "t1", "verdict pass", "Good."))

			notes := v.pushNotes(t)
			if len(notes) != 1 {
				t.Fatalf("notes = %v", notes)
			}
			if strings.Contains(strings.ToLower(notes[0]), "draft") {
				t.Errorf("the note asks for a draft:\n%s", notes[0])
			}
			var warnings int
			for _, l := range lines() {
				if strings.Contains(l, "draft_pr") {
					warnings++
				}
			}
			if warnings != c.warnings {
				t.Errorf("log lines with draft_pr = %d, want %d:\n%s", warnings, c.warnings, strings.Join(lines(), "\n"))
			}
		})
	}
}

// approvePushed runs a repo task through a passed review and a push with the report "Opened PR 7.".
func approvePushed(t *testing.T, v env) {
	t.Helper()
	v.firstReview(t)
	mustOK(t, v.run("review-t1-1", "t1", "verdict pass", "Good."))
	mustOK(t, v.run("worker-t1", "t1", "report pushed", "Opened PR 7."))
}

// approveLocal runs a task of a repo with no remote through a passed review, which approves it without a push.
func approveLocal(t *testing.T, v env) {
	t.Helper()
	v.ws.localOnly = true
	v.firstReview(t)
	mustOK(t, v.run("review-t1-1", "t1", "verdict pass", "Good."))
}

// approveExisting runs a task with a Branch section through a passed review and a push.
func approveExisting(t *testing.T, v env) {
	t.Helper()
	v.seedExisting(t, "")
	v.tick(t)
	mustOK(t, v.run("worker-t1", "t1", "report done", "Rebased."))
	mustOK(t, v.run("review-t1-1", "t1", "verdict pass", "Good."))
	mustOK(t, v.run("worker-t1", "t1", "report pushed", "Pushed."))
}

func TestTheApprovalNoteTellsTheLeadToIntegrate(t *testing.T) {
	noMerge := func(string) (config.Config, error) { return config.Config{NoMerge: true}, nil }
	unreadable := func(string) (config.Config, error) { return config.Config{}, errors.New("bad file") }
	cases := []struct {
		name    string
		cfg     func(string) (config.Config, error)
		approve func(*testing.T, env)
		wants   []string
	}{
		{"pushed", nil, approvePushed, []string{
			"The worker pushed branch feat/t1-title to the remote of some/repo.",
			"The repo folder is /folder/some/repo.",
			"Integrate the branch as your prompt says, then run: sfy task complete t1",
			"The worker reported: Opened PR 7.",
		}},
		{"not pushed", nil, approveLocal, []string{
			"Branch feat/t1-title exists only in the repo folder /folder/some/repo of some/repo.",
			"Integrate the branch as your prompt says, then run: sfy task complete t1",
		}},
		{"no-merge", noMerge, approvePushed, []string{
			"The repo is set to no-merge.",
			"Leave branch feat/t1-title of the repo folder /folder/some/repo for the operator",
			"run: sfy task complete t1",
		}},
		{"unreadable", unreadable, approvePushed, []string{"set to no-merge", "bad file"}},
		{"branch", nil, approveExisting, []string{"existing branch chore/pr-branch", "sfy task complete t1"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := newEnv(t)
			if c.cfg != nil {
				v.e.SetRepoConfig(c.cfg)
			}

			c.approve(t, v)

			notes := v.inbox(t, "lead")
			if len(notes) != 1 {
				t.Fatalf("notes = %v", notes)
			}
			for _, want := range c.wants {
				if !strings.Contains(notes[0].Body, want) {
					t.Errorf("the note lacks %q:\n%s", want, notes[0].Body)
				}
			}
			if strings.Contains(notes[0].Body, "sfy task integrate") {
				t.Errorf("the note names sfy task integrate:\n%s", notes[0].Body)
			}
		})
	}
}
