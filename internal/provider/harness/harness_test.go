package harness_test

import (
	"testing"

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

func TestLookupReportsAnUnknownHarness(t *testing.T) {
	if _, ok := harness.Lookup("none"); ok {
		t.Error(`Lookup("none") found a client`)
	}
}
