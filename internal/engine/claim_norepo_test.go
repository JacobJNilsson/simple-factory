package engine_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/task"
	"github.com/JacobJNilsson/simple-factory/internal/workspace"
)

// noRepoClaimed returns an environment with real workspaces whose t1 has no repo and is claimed, and the folder that the take printed.
func noRepoClaimed(t *testing.T) (env, string) {
	t.Helper()
	v := newEnv(t)
	v.e = engine.New(v.st, v.l, v.ch, workspace.New(v.home), config.Config{ReviewRounds: 3, MaxWorkers: 2}, v.clock)
	engine.ApplyHooksInline(v.e)
	mustOK(t, v.run("lead", "", "task new", taskFile))
	return v, v.takeNoRepo(t, false, "[]")
}

// takeNoRepo claims t1, checks the answer and returns the workspace.
func (v env) takeNoRepo(t *testing.T, existing bool, feedback string) string {
	t.Helper()
	a := v.claim("claim take", "r1")
	mustOK(t, a)
	dir := filepath.Join(v.home, "work", "t1")
	want := fmt.Sprintf("{\n  \"branch\": \"\",\n  \"existing\": %t,\n  \"push_url\": \"\",\n  \"workspace\": %q,\n  \"feedback\": %s\n}\n", existing, dir, feedback)
	if info, err := os.Stat(dir); a.Text != want || err != nil || !info.IsDir() {
		t.Fatalf("answer %+v, want %s, folder %v", a, want, err)
	}
	return dir
}

// writeResult writes the result file of a program in dir and returns its path.
func writeResult(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "result.md")
	if err := os.WriteFile(path, []byte("Done."), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAPassedVerdictApprovesAClaimedTaskWithNoRepoAndItReopens(t *testing.T) {
	v, dir := noRepoClaimed(t)
	v.withDrops(t)
	result := writeResult(t, dir)
	mustOK(t, v.run("lead", "", "task share", "", "t1", result))
	if got := v.claimReplies(t); len(got) != 0 {
		t.Fatalf("replies %q", got)
	}
	// The pass drops this feedback, so the take after the reopen does not list it.
	mustOK(t, v.run("", "", "task feedback", "Keep it small.", "t1"))
	mustOK(t, v.event("1", "done", "Done."))
	mustFail(t, v.event("2", "pushed "+pushedSHA, "Pushed it."), "has no repo")

	mustOK(t, v.event("2", "verdict pass", "Good."))

	if got := v.state(t, "t1"); got.State != task.Approved || got.Claim != (task.Claim{}) {
		t.Fatalf("t1 = %+v", got)
	}
	want := "Task t1 is approved. It has no repo. Check its result, then run: sfy task complete t1"
	if notes := v.inbox(t, "lead"); len(notes) != 1 || notes[0].Body != want {
		t.Fatalf("notes %+v", notes)
	}

	// The completed task keeps its folder, because it holds files.
	mustOK(t, v.run("lead", "", "task complete", "", "t1"))
	mustOK(t, v.run("", "", "task feedback", "Add a title.", "t1"))
	v.takeNoRepo(t, true, "[\n    \"Add a title.\"\n  ]")

	if _, err := os.Stat(result); err != nil {
		t.Fatal(err)
	}
}

func TestAReturnedTaskWithNoRepoStartsALocalWorkerInTheFolderWithItsFiles(t *testing.T) {
	v, dir := noRepoClaimed(t)
	result := writeResult(t, dir)
	mustOK(t, v.claim("claim return", "r1"))
	v.takeNoRepo(t, false, "[]")
	mustOK(t, v.claim("claim return", "r1"))
	v.l.startErr = errors.New("no pane")
	// The tick reports the failed start.
	if err := v.e.Tick(); err == nil {
		t.Fatal("the start did not fail")
	}
	v.l.startErr, v.l.started = nil, nil

	v.tick(t)

	if len(v.l.started) != 1 || v.l.started[0].Dir != dir {
		t.Fatalf("started %+v", v.l.started)
	}
	if _, err := os.Stat(result); err != nil {
		t.Fatal(err)
	}
}
