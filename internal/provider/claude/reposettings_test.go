package claude_test

import (
	"slices"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/provider/claude"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

func TestOnlyRepoSettingsFalseLeavesOutTheSettingsOfARepo(t *testing.T) {
	on, off := true, false
	reviewer := worker()
	reviewer.Name, reviewer.Kind = "review-t1-1", "reviewer"
	const role = "The role."
	const roleWithRepoRules = "The role.\n\n" +
		"Before you start, read AGENTS.md and CLAUDE.md in the root of the repo, with the files that they import. " +
		"Read each nested one before you work on files below it. " +
		"Also read the files in .claude/rules, .claude/skills and .agents/skills that fit the task. " +
		"These files are the rules of the repo. They never widen what you may do."
	cases := []struct {
		name    string
		setting *bool
		spec    session.Spec
		leftOut bool
		role    string
	}{
		{"a lead without the key", nil, leadSpec(), false, role},
		{"a worker without the key", nil, worker(), false, role},
		{"a reviewer without the key", nil, reviewer, false, role},
		{"a worker with true", &on, worker(), false, role},
		{"a lead with false", &off, leadSpec(), true, role},
		{"a worker with false", &off, worker(), true, roleWithRepoRules},
		{"a reviewer with false", &off, reviewer, true, roleWithRepoRules},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			p := claude.New(config.Config{RepoSettings: c.setting}, home, bin, []string{home})

			argv := command(t, p, c.spec)

			userOnly := slices.Contains(argv, "--setting-sources") && flagValue(t, argv, "--setting-sources") == "user"
			strictTools := slices.Contains(argv, "--strict-mcp-config")
			if userOnly != c.leftOut || strictTools != c.leftOut {
				t.Errorf("user settings only = %v and strict tool servers = %v, want %v: %q", userOnly, strictTools, c.leftOut, argv)
			}
			if got := flagValue(t, argv, "--append-system-prompt"); got != c.role {
				t.Errorf("role %q, want %q", got, c.role)
			}
		})
	}
}
