package config_test

import (
	"errors"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
)

const auditor = `
[agents.auditor]
harness = "claude"
ends = "verdict"
session = "round"
`

func TestModelsTakeAKeyForEachClaudeAgent(t *testing.T) {
	home, userHome := writeFactory(t, auditor, "[models]\nauditor = \"opus\"\nworker = \"haiku\"\n")
	cfg, _, err := config.LoadProcess(home, userHome)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		agent, harness string
		verdict        bool
		want           string
	}{
		{"auditor", "claude", true, "opus"},
		{"worker", "claude", false, "haiku"},
		{"push", "claude", false, "haiku"},
		{"worker", "other", false, "haiku"},
		{"push", "other", false, ""},
		{"reviewer", "other", true, ""},
	}
	for _, c := range cases {
		got := cfg.ModelOf(c.agent, c.harness, c.verdict)
		if got != c.want {
			t.Errorf("model of %s on %s = %q, want %q", c.agent, c.harness, got, c.want)
		}
	}
}

func TestModelsRefuseAKeyThatNamesNoClaudeAgent(t *testing.T) {
	home, userHome := writeFactory(t, "", "[models]\ncheck = \"opus\"\n")
	_, _, err := config.LoadProcess(home, userHome)
	var setting *config.SettingError
	if !errors.As(err, &setting) || setting.Setting != "models.check" {
		t.Fatalf("LoadProcess = %v, want an unknown setting models.check", err)
	}
}
