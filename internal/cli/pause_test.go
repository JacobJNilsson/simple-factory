package cli

import (
	"io"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/pause"
)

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

		got, _ := pause.Read(config.Home(env))
		if code != step.code || got.By != step.by {
			t.Fatalf("step %d, %s %s: code %d and by %q, want %d and %q: %s", i, step.agent, step.command, code, got.By, step.code, step.by, errb.String())
		}
	}
	if code := Run([]string{"resume", "t1"}, as(""), strings.NewReader(""), io.Discard, io.Discard); code != exitUsage {
		t.Errorf("sfy resume t1 returns %d, want %d", code, exitUsage)
	}
}
