package up

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/lead"
	"github.com/JacobJNilsson/simple-factory/internal/prompts"
)

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRecordLeadPromptJoinsTheMachineAndTheFactoryAdditions(t *testing.T) {
	userHome := t.TempDir()
	home := filepath.Join(config.FactoriesDir(userHome), "acme")
	writeTestFile(t, filepath.Join(config.DefaultHome(userHome), "prompts", "lead.d", "a.md"), "machine addition")
	writeTestFile(t, filepath.Join(home, "prompts", "lead.d", "b.md"), "factory addition")

	layers, err := config.Layers(home, userHome)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lead.RecordPrompt(home, nil, layers, false); err != nil {
		t.Fatal(err)
	}

	b, err := os.ReadFile(lead.PromptPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "\n\nmachine addition\n\nfactory addition\n\n## Your memory") {
		t.Fatalf("lead-prompt.md lacks the additions before the memory part: %q", b)
	}
}

func TestAWorkerPromptTakesTheAdditionsOfABaseThatTheFactoryFolderKeeps(t *testing.T) {
	userHome := t.TempDir()
	// writeTestFile creates the base with mode 0700, and sfy refuses a base that the group can write.
	base := filepath.Join(userHome, "base")
	home := filepath.Join(config.FactoriesDir(userHome), "acme")
	writeTestFile(t, filepath.Join(home, config.BasesFile), base+"\n")
	writeTestFile(t, filepath.Join(base, "prompts", "worker.d", "a.md"), "kept addition")
	writeTestFile(t, filepath.Join(base, "prompts", "worker.d", "b.md"), "removed addition")
	writeTestFile(t, filepath.Join(home, "prompts", "worker.d", "b.md"), "")

	layers, err := config.Layers(home, userHome)
	if err != nil {
		t.Fatal(err)
	}
	got, err := prompts.Role("worker", layers, false)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.HasSuffix(got, "\n\nkept addition") || strings.Contains(got, "removed addition") {
		t.Fatalf("worker prompt lacks the kept addition or holds the removed one: %q", got)
	}
}
