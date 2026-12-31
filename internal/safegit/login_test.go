package safegit

// The variable GIT_CONFIG_GLOBAL names the global config file that sfy reads, in place of the one in the home folder.

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestReadLoginReadsTheFileThatGitConfigGlobalNames(t *testing.T) {
	home := t.TempDir()
	err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[core]\n\tsshCommand = ssh -F home\n[credential]\n\thelper = store\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	named := loginFiles(t, "", "[core]\n\tsshCommand = ssh -F x\n")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	// A worker or a reviewer that runs the test would ignore GIT_CONFIG_GLOBAL.
	t.Setenv("SFY_AGENT", "")
	t.Setenv("GIT_CONFIG_GLOBAL", named.global)

	got, err := readLogin(t.TempDir(), configFiles{system: named.system})

	if err != nil {
		t.Fatal(err)
	}
	want := []setting{{"core.sshCommand", "ssh -F x"}, {"credential.helper", ""}}
	if !slices.Equal(got, want) {
		t.Errorf("readLogin() = %q, want %q", got, want)
	}
}

func TestAGitErrorNamesGitConfigGlobalAndNotItsValue(t *testing.T) {
	broken := loginFiles(t, "", "[credential\n")
	t.Setenv("SFY_AGENT", "")
	t.Setenv("GIT_CONFIG_GLOBAL", broken.global)

	_, err := readLogin(t.TempDir(), configFiles{system: broken.system})

	var failed *Error
	if !errors.As(err, &failed) {
		t.Fatalf("readLogin() error = %v, want an *Error", err)
	}
	if !strings.Contains(failed.Stderr, "$GIT_CONFIG_GLOBAL") || strings.Contains(failed.Stderr, broken.global) {
		t.Errorf("Stderr = %q, want $GIT_CONFIG_GLOBAL in place of %s", failed.Stderr, broken.global)
	}
}
