package factoryenv_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/factoryenv"
)

// homeWithEnvFile returns a factory folder whose env file has the text and the mode, and is a link to such a file when link is set.
func homeWithEnvFile(t *testing.T, text string, mode os.FileMode, link bool) string {
	t.Helper()
	home := t.TempDir()
	path := filepath.Join(home, "private", "env")
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	file := path
	if link {
		file = filepath.Join(home, "target")
		if err := os.Symlink(file, path); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, mode); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestRead(t *testing.T) {
	const value = "placeholder-value"
	tests := []struct {
		name string
		text string
		mode os.FileMode
		// link makes the env file a link to a file with text.
		link    bool
		want    []string
		refused bool
		// line is the line that the error names, or 0 for a refusal of the whole file.
		line int
	}{
		{name: "a good file", text: "# a comment\nA_TOKEN=" + value + "\nGH_CONFIG_DIR=/a=b\n", mode: 0o600, want: []string{"A_TOKEN=" + value, "GH_CONFIG_DIR=/a=b"}},
		{name: "a link", text: "A_TOKEN=" + value, mode: 0o600, link: true, refused: true},
		{name: "mode 0644", text: "A_TOKEN=" + value, mode: 0o644, refused: true},
		{name: "a bad name", text: "A_TOKEN=x\na_token=" + value, mode: 0o600, refused: true, line: 2},
		{name: "a reserved name", text: "CLAUDE_CODE_OAUTH_TOKEN=" + value, mode: 0o600, refused: true, line: 1},
		{name: "a Claude Code setting", text: "CLAUDE_CONFIG_DIR=" + value, mode: 0o600, refused: true, line: 1},
		{name: "a program's options", text: "NODE_OPTIONS=" + value, mode: 0o600, refused: true, line: 1},
		{name: "a reserved prefix", text: "GIT_DIR=" + value, mode: 0o600, refused: true, line: 1},
		{name: "a line without =", text: "#\n" + value, mode: 0o600, refused: true, line: 2},
		{name: "a NUL in a value", text: "A_TOKEN=" + value + "\x00PATH=/tmp", mode: 0o600, refused: true, line: 1},
		{name: "a name twice", text: "A_TOKEN=x\nA_TOKEN=" + value, mode: 0o600, refused: true, line: 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			home := homeWithEnvFile(t, tc.text, tc.mode, tc.link)

			got, err := factoryenv.Read(home)

			var refusal *factoryenv.Error
			if errors.As(err, &refusal) != tc.refused || (!tc.refused && err != nil) {
				t.Fatalf("Read: %v, want a refusal: %v", err, tc.refused)
			}
			if tc.refused && (refusal.Line != tc.line || strings.Contains(fmt.Sprint(refusal), value)) {
				t.Errorf("Read: %v (line %d), want line %d and no value", err, refusal.Line, tc.line)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("Read = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestReadOfAFactoryWithoutTheFileAddsNothing(t *testing.T) {
	got, err := factoryenv.Read(t.TempDir())

	if err != nil || got != nil {
		t.Fatalf("Read = %q, %v, want nothing", got, err)
	}
}
