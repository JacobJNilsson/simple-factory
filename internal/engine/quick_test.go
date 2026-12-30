package engine_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// The list quick runs no reviewer, so a task with a repo never starts in it, and quick_list = false refuses it for every task.

const quickTask = taskFile + "\n## List\n\nquick\n"

func TestAQuickTaskGoesToTheLeadWithoutAReviewAfterARepairedCheck(t *testing.T) {
	v := newEnv(t)
	fc := &fakeChecker{}
	v.e.SetChecker(fc)
	mustOK(t, v.run("lead", "", "task new", taskFile+"\n## Check\n\nmake check\n\n## List\n\nquick\n"))
	v.tick(t)
	mustOK(t, v.run("worker-t1", "t1", "report done", "All done."))

	fc.dones[0](engine.CheckResult{Err: errors.New("exit status 1"), Output: "gap\n"})

	if tk := v.state(t, "t1"); tk.State != task.Feedback || tk.Round != 1 {
		t.Fatalf("got %s round %d, want feedback round 1", tk.State, tk.Round)
	}
	if !strings.Contains(workerBody(t, v), "gap") {
		t.Fatal("the worker did not get the check's output")
	}

	mustOK(t, v.run("worker-t1", "t1", "report done", "Repaired."))
	fc.dones[1](engine.CheckResult{})

	if tk := v.state(t, "t1"); tk.State != task.Approved {
		t.Fatalf("state = %s, want approved", tk.State)
	}
	if got := v.reviewerPrompts(); len(got) != 0 {
		t.Fatalf("reviewers started: %v, want none", got)
	}
	msgs := v.inbox(t, "lead")
	if len(msgs) != 1 || !strings.Contains(msgs[0].Body, "Check its result, then run: sfy task complete t1") {
		t.Fatalf("lead inbox: %+v", msgs)
	}
}

func TestQuickIsRefused(t *testing.T) {
	const repoSection = "\n## Repo\n\n/some/repo\n"
	cases := []struct {
		name      string
		process   string
		quickList bool
		file      string
		mention   string
	}{
		{name: "with a repo", quickList: true, file: quickTask + repoSection, mention: "a task with a ## Repo section cannot start in list quick"},
		{
			name: "with a repo, through the start key", process: `start = "quick"`, quickList: true,
			file: taskFile + repoSection, mention: "a task with a ## Repo section cannot start in list quick",
		},
		{name: "turned off", quickList: false, file: quickTask, mention: "quick_list = false"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := newEnv(t)
			v.e = engine.New(v.st, v.l, v.ch, v.ws, config.Config{QuickList: tc.quickList}, v.clock)
			v.setProcess(t, tc.process)
			v.seed(t, task.Queued, 0)

			created := v.run("lead", "", "task new", tc.file)
			edited := v.run("lead", "", "task edit", tc.file, "t1")

			mustFail(t, created, tc.mention)
			mustFail(t, edited, tc.mention)
		})
	}
}

func TestTaskShowAndTaskListNameAListThatIsNotBuild(t *testing.T) {
	v := newEnv(t)
	v.queue(t, 1)
	mustOK(t, v.run("lead", "", "task new", quickTask))

	cases := []struct {
		command string
		json    bool
		args    []string
		want    string
	}{
		{command: "task list", want: "\tlist: quick\n"},
		{command: "task show", args: []string{"t2"}, want: "List: quick\n"},
		{command: "task list", json: true, want: `"list": "quick"`},
		{command: "task show", json: true, args: []string{"t2"}, want: `"list": "quick"`},
	}
	for _, tc := range cases {
		req := protocol.Request{Caller: protocol.Caller{Agent: protocol.Lead}, Command: tc.command, Args: tc.args, JSON: tc.json}

		got := v.e.Handle(req)

		mustOK(t, got)
		// One match means that t1, which starts in build, names no list.
		if strings.Count(got.Text, tc.want) != 1 {
			t.Errorf("%s (JSON %t) does not hold %q once:\n%s", tc.command, tc.json, tc.want, got.Text)
		}
	}
}
