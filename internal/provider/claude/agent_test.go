package claude_test

import (
	"slices"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/provider/claude"
)

func TestAnAgentSessionTakesTheRulesOfItsAgent(t *testing.T) {
	home := t.TempDir()
	cfg := config.Config{SessionRules: map[string]config.SessionRule{"loader": {Allow: []string{"Bash(dbt run *)"}}}}
	p := claude.New(cfg, home, bin, []string{home})
	spec := worker()
	spec.Name, spec.Agent = "loader-t1", "loader"

	command(t, p, spec)

	if allow := readSettings(t, home, "loader-t1").Permissions.Allow; !slices.Contains(allow, "Bash(dbt run *)") {
		t.Fatalf("allow = %v, want the rule of session_rules.loader", allow)
	}
}

func TestTheRulesOfTheAgentFollowTheSessionRules(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	home := t.TempDir()
	cfg := config.Config{SessionRules: map[string]config.SessionRule{
		"worker": {Allow: []string{"Bash(git fetch *)"}, ExcludedCommands: []string{"git fetch *"}},
	}}
	p := claude.New(cfg, home, bin, []string{home})
	spec := worker()
	spec.Allow, spec.ExcludedCommands = []string{"Bash(gh pr view *)"}, []string{"gh *"}

	command(t, p, spec)

	s := readSettings(t, home, "worker-t1")
	fetch := slices.Index(s.Permissions.Allow, "Bash(git fetch *)")
	if view := slices.Index(s.Permissions.Allow, "Bash(gh pr view *)"); fetch < 0 || view != fetch+1 {
		t.Errorf("allow = %v, want the agent's rule after the session rule", s.Permissions.Allow)
	}
	if want := []string{"sfy report *", "sfy inbox", "git fetch *", "gh *"}; !slices.Equal(s.Sandbox.ExcludedCommands, want) {
		t.Errorf("excludedCommands = %v, want %v", s.Sandbox.ExcludedCommands, want)
	}
}

func TestAReadOnlyAgentGetsNoEditTools(t *testing.T) {
	p, home := setup(t, bin)
	spec := worker()
	spec.ReadOnly = true

	command(t, p, spec)

	deny := readSettings(t, home, "worker-t1").Permissions.Deny
	for _, tool := range []string{"Edit", "Write", "NotebookEdit"} {
		if !slices.Contains(deny, tool) {
			t.Errorf("deny = %v, want %s", deny, tool)
		}
	}
}

func TestAReviewerAgentThatKeepsEditMayEdit(t *testing.T) {
	p, home := setup(t, bin)
	spec := reviewerSpec()
	spec.Agent, spec.Role = "auditor", "reviewer"

	command(t, p, spec)

	if deny := readSettings(t, home, spec.Name).Permissions.Deny; slices.Contains(deny, "Edit") || !slices.Contains(deny, "AskUserQuestion") {
		t.Fatalf("deny = %v, want questions denied and edits allowed", deny)
	}
}

func TestAnAgentsOwnListsReplaceTheFactoryLists(t *testing.T) {
	p, home := setupSandbox(t)
	spec := worker()
	spec.DenyRead, spec.AllowWrite = &[]string{"~/.secret"}, &[]string{}

	command(t, p, spec)

	fs := readSettings(t, home, "worker-t1").Sandbox.Filesystem
	if !slices.Contains(fs.DenyRead, "~/.secret") || slices.Contains(fs.DenyRead, "~/.ssh") || len(fs.AllowWrite) != 0 {
		t.Fatalf("filesystem = %+v, want the agent's own lists", fs)
	}
}

func TestAnUnsandboxedAgentGetsNoSandbox(t *testing.T) {
	p, home := setup(t, bin)
	spec := worker()
	spec.Unsandboxed = true

	command(t, p, spec)

	if s := readSettings(t, home, "worker-t1"); s.Sandbox != nil {
		t.Fatalf("sandbox = %+v, want none", s.Sandbox)
	}
}
