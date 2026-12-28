// A session_rules table takes allow and excluded_commands, and each holds a list of strings.
// CheckConfig names the file that set any other value, so the operator knows which layer to edit.

package claude_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/process"
	"github.com/JacobJNilsson/simple-factory/internal/provider/claude"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("MkdirAll: %s", err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("WriteFile: %s", err)
	}
}

func TestCheckConfigNamesTheFileOfAWrongType(t *testing.T) {
	tests := []struct {
		name string
		// lower and upper are the keys of session_rules.worker in the factory folder and in the override ~/.sfy.
		lower, upper string
		badKey       string
		badInUpper   bool
	}{
		{name: "number in the lower file", lower: `allow = 1`, upper: `excluded_commands = ["a *"]`, badKey: "allow"},
		{name: "table over a list", lower: `allow = ["Bash(a *)"]`, upper: `allow = { a = 1 }`, badKey: "allow", badInUpper: true},
		{name: "empty table over a list", lower: `allow = ["Bash(a *)"]`, upper: `allow = {}`, badKey: "allow", badInUpper: true},
		{name: "number in a list", lower: `allow = ["Bash(a *)"]`, upper: `excluded_commands = [1]`, badKey: "excluded_commands", badInUpper: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			userHome := t.TempDir()
			home := filepath.Join(config.FactoriesDir(userHome), "acme")
			// The override ~/.sfy lies nearer than the factory folder, so its file is the upper one.
			lower := filepath.Join(home, "config.toml")
			upper := filepath.Join(config.DefaultHome(userHome), "config.toml")
			writeFile(t, filepath.Join(home, "folder"), "/work/acme\n")
			writeFile(t, lower, "[session_rules.worker]\n"+tc.lower+"\n")
			writeFile(t, upper, "[session_rules.worker]\n"+tc.upper+"\n")
			cfg, err := config.LoadFactory(home, userHome)
			if err != nil {
				t.Fatalf("LoadFactory: %s", err)
			}
			sources, err := config.Sources(home, userHome)
			if err != nil {
				t.Fatalf("Sources: %s", err)
			}

			err = claude.CheckConfig(cfg, process.Default(), home, sources)

			file := lower
			if tc.badInUpper {
				file = upper
			}
			want := "config: " + file + ": session_rules.worker." + tc.badKey + " must be a list of strings"
			if err == nil || err.Error() != want {
				t.Fatalf("CheckConfig = %v, want %s", err, want)
			}
		})
	}
}
