package mux

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Scripted starts each session from a launch script, so the start template gets a short {command} whatever the command's size.

// longArgument returns a word of more than 25 KiB that holds every character a shell treats in a special way.
// The tests pass it through a launch script and compare what arrives with it.
func longArgument() string {
	return strings.Repeat("it's \"$HOME\" `id` \\ \\n $(id)\n", 1000)
}

// limitedStart is a start template that refuses a {command} of 16384 bytes or more, as tmux does, and runs any shorter one.
const limitedStart = `n=$(wc -c <<'SFYEND'
{command}
SFYEND
)
if [ "$n" -gt 16384 ]; then echo "command too long" >&2; exit 1; fi
{command}`

func TestScriptedRunsALongCommandWithItsExactWords(t *testing.T) {
	sessions := filepath.Join(t.TempDir(), "it's here", "sessions")
	out := filepath.Join(t.TempDir(), "out")
	m := Scripted(Prefixed(Runner(Templates{Start: limitedStart}), "pre-"), sessions)
	word := longArgument()

	err := m.Start("lead", t.TempDir(), []string{"/bin/sh", "-c", `printf %s "$1" > "$2"`, "sh", word, out})
	if err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != word {
		t.Errorf("the command got %d bytes that differ from the %d bytes it was given", len(got), len(word))
	}
	if _, err := os.Stat(filepath.Join(sessions, "lead", "launch.sh")); err != nil {
		t.Error(err)
	}
}

func TestScriptedReplacesTheScriptAtEachStart(t *testing.T) {
	sessions := t.TempDir()
	script := filepath.Join(sessions, "lead", "launch.sh")
	if err := os.MkdirAll(filepath.Dir(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte("old text\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := Scripted(Runner(Templates{Start: "{command}"}), sessions)

	if err := m.Start("lead", t.TempDir(), []string{"true", "first"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Start("lead", t.TempDir(), []string{"true", "second"}); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	if want := "#!/bin/sh\nexec 'true' 'second'\n"; string(got) != want {
		t.Errorf("script = %q, want %q", got, want)
	}
	info, err := os.Stat(script)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Errorf("mode = %v, want 0700", info.Mode().Perm())
	}
	if left, _ := filepath.Glob(filepath.Join(sessions, "lead", "launch-*")); len(left) != 0 {
		t.Errorf("temporary files remain: %v", left)
	}
}

func TestScriptedStartsNothingWhenItCannotWriteTheScript(t *testing.T) {
	sessions := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(sessions, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r := &recordingMux{}

	err := Scripted(r, sessions).Start("lead", t.TempDir(), []string{"true"})

	if err == nil {
		t.Error("Start succeeded, want an error")
	}
	if len(r.calls) != 0 {
		t.Errorf("calls = %v, want none", r.calls)
	}
}
