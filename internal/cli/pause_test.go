package cli

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/pause"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

// The caller is in factory web unless home says otherwise, and web and api of a step name who paused each one.
func TestPauseOfOtherFactoriesKeepsTheCallerRules(t *testing.T) {
	user := t.TempDir()
	web, api := filepath.Join(config.FactoriesDir(user), "web"), filepath.Join(config.FactoriesDir(user), "api")
	for _, dir := range []string{web, api} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	const op, lw, la = "operator", "the lead of factory web", "the lead of factory api"
	steps := []struct {
		row, agent, command, home, out, web, api string
		code                                     int
	}{
		{row: "lead without the right, another", agent: "lead", command: "pause api", code: exitFailed, out: "--allow-others"},
		{row: "lead without the right, all", agent: "lead", command: "pause --all", code: exitFailed, out: "--allow-others"},
		{row: "lead without the right, resume another", agent: "lead", command: "resume api", code: exitFailed, out: "--allow-others"},
		{row: "lead without the right, resume all", agent: "lead", command: "resume --all", code: exitFailed, out: "--allow-others"},
		{row: "lead without the right, own by name", agent: "lead", command: "pause web", web: lw},
		{row: "lead resumes its own", agent: "lead", command: "resume web"},
		{row: "lead gives the right", agent: "lead", command: "pause --allow-others", code: exitFailed, out: "only the operator"},
		{row: "worker gives the right", agent: "worker-t1", command: "pause --allow-others", code: exitFailed},
		{row: "reviewer gives the right", agent: "review-t1-1", command: "pause --allow-others", code: exitFailed},
		{row: "operator gives the right", command: "pause --allow-others"},
		{row: "worker", agent: "worker-t1", command: "pause --all", code: exitFailed},
		{row: "reviewer", agent: "review-t1-1", command: "pause api", code: exitFailed},
		{row: "unknown factory", command: "pause none", code: exitFailed, out: "no factory none"},
		{row: "unknown exception", command: "pause --all --except api,none", code: exitFailed, out: "nothing is paused"},
		{row: "lead, all", agent: "lead", command: "pause --all --except api", web: lw},
		{row: "lead resumes its pause of all", agent: "lead", command: "resume --all"},
		{row: "lead, another", agent: "lead", command: "pause api", api: lw},
		{row: "lead resumes another", agent: "lead", command: "resume api"},
		{row: "operator, another", command: "pause api", api: op},
		{row: "lead keeps the operator's pause", agent: "lead", command: "pause api", api: op},
		{row: "operator, all", command: "pause --all", web: op, api: op},
		{row: "lead resumes the operator's other", agent: "lead", command: "resume api", code: exitFailed, web: op, api: op},
		{row: "lead excepts itself", agent: "lead", command: "resume", code: exitFailed, web: op, api: op},
		{row: "lead excepts itself with all", agent: "lead", command: "pause --all --except web", code: exitFailed, web: op, api: op},
		{row: "lead resumes the operator's all", agent: "lead", command: "resume --all", code: exitFailed, web: op, api: op},
		{row: "operator excepts one", command: "resume web", api: op},
		{row: "operator resumes all, lists the single one", command: "resume --all", out: "Factory api stays paused by operator.", api: op},
		{row: "operator resumes another", command: "resume api"},
		{row: "lead of api, own", agent: "lead", home: api, command: "pause", api: la},
		{row: "another factory's lead resumes it", agent: "lead", command: "resume api", code: exitFailed, api: la},
		{row: "operator ends a lead's", command: "resume api"},
		{row: "lead takes the right back", agent: "lead", command: "pause --deny-others", code: exitFailed},
		{row: "operator takes the right back", command: "pause --deny-others"},
		{row: "lead after that", agent: "lead", command: "pause api", code: exitFailed},
	}
	for _, step := range steps {
		env := envOf(map[string]string{"HOME": user, "SFY_HOME": cmp.Or(step.home, web), "SFY_AGENT": step.agent})
		var out strings.Builder

		code := Run(strings.Fields(step.command), env, strings.NewReader(""), &out, &out)

		gotWeb, _ := pause.Read(web, user, "web")
		gotAPI, _ := pause.Read(api, user, "api")
		if code != step.code || gotWeb.Who() != step.web || gotAPI.Who() != step.api || !strings.Contains(out.String(), step.out) {
			t.Fatalf("%s: code %d, web %q, api %q, output %q", step.row, code, gotWeb.Who(), gotAPI.Who(), out.String())
		}
	}
}

func TestPauseNamesAProcessThatDoesNotReadIt(t *testing.T) {
	env := noSocket(t, nil)
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "unix", filepath.Join(config.Home(env), "sfy.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		// Read the whole request first, so the client's write cannot hit a closed socket.
		_, _ = bufio.NewReader(conn).ReadBytes('\n')
		_ = json.NewEncoder(conn).Encode(protocol.Answer{Error: `unknown command "pause probe"`})
	}()
	var errb strings.Builder

	code := Run([]string{"pause"}, env, strings.NewReader(""), io.Discard, &errb)

	if code != exitOK || !strings.Contains(errb.String(), "Run sfy restart there") {
		t.Fatalf("code %d, stderr %q", code, errb.String())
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
