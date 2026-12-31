package harness_test

import (
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/process"
	"github.com/JacobJNilsson/simple-factory/internal/provider/codex"
	"github.com/JacobJNilsson/simple-factory/internal/provider/harness"
)

func TestLookupFindsTheDefaultHarness(t *testing.T) {
	client, ok := harness.Lookup(harness.Default)
	if !ok {
		t.Fatalf("Lookup(%q) found no client", harness.Default)
	}

	env := func(key string) string {
		if key == "CLAUDE_CODE_SESSION_ID" {
			return "s-1"
		}
		return ""
	}
	if got := client.Session(env); got != "s-1" {
		t.Errorf("Session() = %q, want %q", got, "s-1")
	}
}

func TestAdaptersHoldsOneAdapterForEachSessionHarness(t *testing.T) {
	home := t.TempDir()

	adapters := harness.Adapters(config.Config{}, home, "/bin/sfy", []string{home})

	want := process.SessionHarnesses()
	got := slices.Sorted(maps.Keys(adapters))
	if !slices.Equal(got, want) {
		t.Fatalf("adapter names %v, want %v", got, want)
	}
	if adapters[harness.Default] == nil {
		t.Fatalf("Adapters has a nil adapter for %q", harness.Default)
	}
}

func TestCheckRefusesAClaudeCodeTableOfACodexAgent(t *testing.T) {
	proc, err := process.Parse("claude", process.SessionHarnesses(), "[agents.worker]\nharness = \"codex\"\n")
	if err != nil {
		t.Fatalf("Parse: %s", err)
	}
	cfg := config.Config{SessionRules: map[string]map[string]any{"worker": {"allow": []any{"Bash(ls)"}}}}

	err = harness.Check(cfg, proc, t.TempDir(), nil)

	var refused *codex.ClaudeTableError
	if !errors.As(err, &refused) || *refused != (codex.ClaudeTableError{Table: "session_rules", Agent: "worker"}) {
		t.Errorf("Check = %v, want a refusal of session_rules.worker", err)
	}
}

func TestLookupReportsAnUnknownHarness(t *testing.T) {
	if _, ok := harness.Lookup("none"); ok {
		t.Error(`Lookup("none") found a client`)
	}
}
