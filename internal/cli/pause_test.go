package cli

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/pause"
)

// The caller is in factory web, and web and api of a step name who paused each one.
func TestPauseOfNamedAndAllFactoriesKeepsTheCallerRules(t *testing.T) {
	user := t.TempDir()
	web, api := filepath.Join(config.FactoriesDir(user), "web"), filepath.Join(config.FactoriesDir(user), "api")
	for _, dir := range []string{web, api} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	const op, ld = pause.Operator, pause.Lead
	steps := []struct {
		row, agent, command, out, web, api string
		code                               int
	}{
		{row: "lead, another", agent: "lead", command: "pause api", code: exitFailed, out: "only the operator"},
		{row: "lead, all", agent: "lead", command: "pause --all", code: exitFailed, out: "only the operator"},
		{row: "worker", agent: "worker-t1", command: "pause --all", code: exitFailed},
		{row: "reviewer", agent: "review-t1-1", command: "pause api", code: exitFailed},
		{row: "unknown factory", command: "pause none", code: exitFailed, out: "no factory none"},
		{row: "unknown exception", command: "pause --all --except api,none", code: exitFailed, out: "nothing is paused"},
		{row: "operator pauses one", command: "pause api", api: op},
		{row: "operator resumes one", command: "resume api"},
		{row: "operator pauses all but one", command: "pause --all --except api", web: op},
		{row: "new exceptions replace the old", command: "pause --all", web: op, api: op},
		{row: "lead resumes under the operator's all", agent: "lead", command: "resume", code: exitFailed, web: op, api: op},
		{row: "lead resumes all", agent: "lead", command: "resume --all", code: exitFailed, web: op, api: op},
		{row: "operator pauses one of all", command: "pause api", web: op, api: op},
		{row: "operator excepts one", command: "resume web", api: op},
		{row: "operator resumes all and lists the single pause", command: "resume --all", out: "Factory api stays paused by operator.", api: op},
		{row: "lead resumes another", agent: "lead", command: "resume api", code: exitFailed, api: op},
		{row: "operator resumes the single pause", command: "resume api"},
		{row: "lead pauses its own", agent: "lead", command: "pause", web: ld},
		{row: "operator pauses all over it", command: "pause --all --except api", web: op},
		{row: "lead adds no exception", agent: "lead", command: "resume", code: exitFailed, web: op},
		{row: "the lead's own pause is gone", command: "resume --all"},
	}
	for _, step := range steps {
		env := envOf(map[string]string{"HOME": user, "SFY_HOME": web, "SFY_AGENT": step.agent})
		var out strings.Builder

		code := Run(strings.Fields(step.command), env, strings.NewReader(""), &out, &out)

		gotWeb, _ := pause.Read(web, user, "web")
		gotAPI, _ := pause.Read(api, user, "api")
		if code != step.code || gotWeb.By != step.web || gotAPI.By != step.api || !strings.Contains(out.String(), step.out) {
			t.Fatalf("%s: code %d, web %q, api %q, output %q", step.row, code, gotWeb.By, gotAPI.By, out.String())
		}
	}
}

func TestPauseAndResumeKeepTheCallerRules(t *testing.T) {
	env := noSocket(t, nil)
	as := func(agent string) func(string) string {
		return func(k string) string {
			if k == "SFY_AGENT" {
				return agent
			}
			return env(k)
		}
	}
	steps := []struct {
		agent, command string
		code           int
		by             string
	}{
		{"worker-t1", "pause", exitFailed, ""},
		{"review-t1-1", "pause", exitFailed, ""},
		{"lead", "pause", exitOK, pause.Lead},
		{"worker-t1", "resume", exitFailed, pause.Lead},
		{"lead", "resume", exitOK, ""},
		{"", "pause", exitOK, pause.Operator},
		{"lead", "pause", exitOK, pause.Operator},
		{"lead", "resume", exitFailed, pause.Operator},
		{"", "resume", exitOK, ""},
	}
	for i, step := range steps {
		var errb strings.Builder

		code := Run([]string{step.command}, as(step.agent), strings.NewReader(""), io.Discard, &errb)

		got, _ := pause.ReadOwn(config.Home(env))
		if code != step.code || got.By != step.by {
			t.Fatalf("step %d, %s %s: code %d and by %q, want %d and %q: %s", i, step.agent, step.command, code, got.By, step.code, step.by, errb.String())
		}
	}
	if code := Run([]string{"resume", "web", "api"}, as(""), strings.NewReader(""), io.Discard, io.Discard); code != exitUsage {
		t.Errorf("sfy resume web api returns %d, want %d", code, exitUsage)
	}
}
