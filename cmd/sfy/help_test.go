package main

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/up"
)

// files returns the content of each file below dir by its path.
func files(t *testing.T, dir string) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		found[path] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestHelpAfterAnyCommandPrintsItsUsageAndChangesNoFile(t *testing.T) {
	// The commands that are no socket command, and command lines that give arguments before the flag.
	commands := []string{
		"up", "register", "hooks install", "config", "label", "factories", "features", "help", "lead status",
		"restart", "hook", "hook --user", "pause", "resume", "run", "serve", "factory-folder",
		"task feedback t1", "send lead", "claim report t1 ref 1 done",
	}
	for _, c := range protocol.Commands {
		if c.Form != nil {
			commands = append(commands, c.Name)
		}
	}
	for _, command := range commands {
		for _, flag := range []string{"--help", "-h"} {
			t.Run(command+" "+flag, func(t *testing.T) {
				home, a, out := labelFactory(t)
				if err := os.WriteFile(filepath.Join(home, "label"), []byte("Kept\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				userHome := a.getenv("HOME")
				a.start = func(up.Mode) error {
					t.Error("sfy started")
					return nil
				}
				a.stdin = strings.NewReader("")
				before := files(t, userHome)
				words := strings.Fields(command)

				code := a.run(append(slices.Clone(words), flag))

				if code != 0 || !strings.HasPrefix(out.String(), "usage:") || !strings.Contains(out.String(), "sfy "+words[0]) {
					t.Errorf("code %d, stdout %q, want 0 and the usage of sfy %s", code, out.String(), words[0])
				}
				if after := files(t, userHome); !maps.Equal(before, after) {
					t.Errorf("files %q, want %q", after, before)
				}
			})
		}
	}
}

func TestHelpPrintsOnlyTheLinesOfTheCommand(t *testing.T) {
	_, a, out := labelFactory(t)

	a.run([]string{"task", "share", "--help"})

	want := "usage:\n" +
		"  sfy task share <id> <file...>\n" +
		"                       copy files into the task's shared folder, which its worker and reviewers may read (lead only)\n"
	if out.String() != want {
		t.Errorf("stdout %q, want %q", out.String(), want)
	}
}
