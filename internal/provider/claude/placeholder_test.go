package claude_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/provider/claude"
)

func TestTwoFactoriesThatShareALayerFileGetRulesForTheirOwnFolder(t *testing.T) {
	userHome := t.TempDir()
	t.Setenv("HOME", userHome)
	shared := filepath.Join(userHome, "layer.toml")
	writeFile(t, shared, `
[session_rules.lead]
allow = ["Edit({factory}/canvas.html)", "Bash(awk {print})", "Edit(src/*.{ts,tsx})"]

[session_settings.lead.permissions]
deny = ["Read({factory}/secret/**)"]
`)
	for _, name := range []string{"one", "two"} {
		home := filepath.Join(config.FactoriesDir(userHome), name)
		if err := os.MkdirAll(filepath.Join(home, "config.d"), 0o700); err != nil {
			t.Fatalf("MkdirAll: %s", err)
		}
		if err := os.Symlink(shared, filepath.Join(home, "config.d", "50-shared.toml")); err != nil {
			t.Fatalf("Symlink: %s", err)
		}
		cfg, err := config.LoadFactory(home, userHome)
		if err != nil {
			t.Fatalf("LoadFactory: %s", err)
		}
		spec := leadSpec()
		spec.Allow = []string{"Read({factory}/notes.md)"}

		command(t, claude.New(cfg, home, "/usr/bin/sfy", nil), spec)

		got := readSettings(t, home, spec.Name).Permissions
		for _, want := range []string{"Edit(/" + home + "/canvas.html)", "Read(/" + home + "/notes.md)", "Bash(awk {print})", "Edit(src/*.{ts,tsx})"} {
			if !slices.Contains(got.Allow, want) {
				t.Errorf("allow of %s = %q, want %s", name, got.Allow, want)
			}
		}
		if want := "Read(/" + home + "/secret/**)"; !slices.Contains(got.Deny, want) {
			t.Errorf("deny of %s = %q, want %s", name, got.Deny, want)
		}
	}
}

func TestCheckConfigRefusesAPlaceholderThatSfyCannotReplaceSafely(t *testing.T) {
	const rulesKey, denyKey, agentKey = "session_rules.lead.allow", "session_settings.lead.permissions.deny", "agents.worker.permissions.allow"
	const (
		unknown   = "the rule %[1]s has the unknown placeholder {home}"
		misplaced = "the rule %[1]s may hold {factory} only at the start of the path of a Read or Edit rule, followed by /"
		parent    = `the rule %[1]s may hold no ".." after {factory}`
		special   = "the rule %[1]s cannot name the factory folder %[2]s, because its path has a character with a meaning in rules"
	)
	tests := []struct {
		name, factory, key, rule string
		// want is the reason of the error, and an empty want means that the rule is legal. %[1]s stands for the rule and %[2]s for the factory folder.
		want string
	}{
		{name: "braces of a command", key: rulesKey, rule: "Bash(awk {print} {home}/x)"},
		{name: "braces inside a path", key: rulesKey, rule: "Edit(src/{name}/*.{ts,tsx})"},
		{name: "special path without the placeholder", factory: "a(*)", key: rulesKey, rule: "Edit(notes.md)"},
		{name: "unknown placeholder", key: rulesKey, rule: "Edit({home}/canvas.html)", want: unknown},
		{name: "in a command", key: denyKey, rule: "Bash(cat {factory}/x)", want: misplaced},
		{name: "inside a path", key: agentKey, rule: "Read(a/{factory}/x)", want: misplaced},
		{name: "twice", key: rulesKey, rule: "Read({factory}/{factory})", want: misplaced},
		{name: "no slash", key: rulesKey, rule: "Edit({factory}*)", want: misplaced},
		{name: "parent folder", key: rulesKey, rule: "Edit({factory}/../x)", want: parent},
		{name: "star in the factory path", factory: "a*", key: rulesKey, rule: "Edit({factory}/x)", want: special},
		{name: "parenthesis in the factory path", factory: "a)", key: agentKey, rule: "Edit({factory}/x)", want: special},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			userHome := t.TempDir()
			factory := tc.factory
			if factory == "" {
				factory = "acme"
			}
			home := filepath.Join(config.FactoriesDir(userHome), factory)
			file := filepath.Join(home, "config.toml")
			dot := strings.LastIndex(tc.key, ".")
			writeFile(t, file, "["+tc.key[:dot]+"]\n"+tc.key[dot+1:]+" = ['"+tc.rule+"']\n")
			cfg, proc, err := config.LoadProcess(home, userHome)
			if err != nil {
				t.Fatalf("LoadProcess: %s", err)
			}
			sources, err := config.Sources(home, userHome)
			if err != nil {
				t.Fatalf("Sources: %s", err)
			}

			err = claude.CheckConfig(cfg, proc, home, sources)

			if tc.want == "" {
				if err != nil {
					t.Fatalf("CheckConfig = %s, want no error", err)
				}
				return
			}
			want := "config: " + file + ": " + tc.key + ": " + strings.NewReplacer("%[1]s", tc.rule, "%[2]s", home).Replace(tc.want)
			if err == nil || err.Error() != want {
				t.Fatalf("CheckConfig = %v, want %s", err, want)
			}
		})
	}
}
