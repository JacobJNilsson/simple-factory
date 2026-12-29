package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/up"
)

// inEmptyFolder runs sfy with a name prefix in a working folder below a home folder that has no factory.
func inEmptyFolder(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	home := t.TempDir()
	work := filepath.Join(home, "work")
	if err := os.Mkdir(work, 0o755); err != nil {
		t.Fatal(err)
	}
	before, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(work); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(before) })
	env := func(k string) string {
		switch k {
		case "HOME":
			return home
		case "SFY_NAME_PREFIX":
			return "lfy-"
		}
		return ""
	}
	var out, errb bytes.Buffer
	a := app{getenv: env, stdout: &out, stderr: &errb}
	code = a.run(args)
	return code, out.String(), errb.String()
}

// inFolderOfPrefixes runs sfy with the name prefix run in a working folder that has one factory for each name prefix of has.
// It returns those factory folders and the number of factories that exist afterwards.
func inFolderOfPrefixes(t *testing.T, run string, has []string, args ...string) (code int, stdout, stderr string, made []string, factories int) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(home, "web")
	if err := os.Mkdir(work, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, prefix := range has {
		folder, err := config.CreateFactory(home, work, prefix)
		if err != nil {
			t.Fatal(err)
		}
		made = append(made, folder)
	}
	before, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(work); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(before) })
	env := func(k string) string {
		switch k {
		case "HOME":
			return home
		case "SFY_NAME_PREFIX":
			return run
		}
		return ""
	}
	var out, errb bytes.Buffer
	// Only a hook reads stdin. Its input names a session that no factory has registered as its lead.
	a := app{getenv: env, stdin: strings.NewReader(`{"session_id":"unregistered"}`), stdout: &out, stderr: &errb}
	a.start = func(mode up.Mode) error { return up.Command(nil, env, &out, &errb, mode) }
	code = a.run(args)
	entries, err := os.ReadDir(config.FactoriesDir(home))
	if err != nil {
		t.Fatal(err)
	}
	return code, out.String(), errb.String(), made, len(entries)
}

func TestUpAndRestartWithAPrefixRefuseAFolderWithAFactoryOfAnotherNamePrefix(t *testing.T) {
	for _, args := range [][]string{{"up"}, {"up", "--headless"}, {"restart"}, {"restart", "--headless"}} {
		code, stdout, stderr, made, factories := inFolderOfPrefixes(t, "no-", []string{"ex-"}, args...)

		if code != 1 || stdout != "" {
			t.Errorf("%v: code %d, stdout %q, want 1 and nothing", args, code, stdout)
		}
		for _, want := range []string{made[0], "SFY_NAME_PREFIX=ex-", "SFY_HOME", "sfy up --new-factory"} {
			if !strings.Contains(stderr, want) {
				t.Errorf("%v: stderr %q lacks %q", args, stderr, want)
			}
		}
		if factories != 1 {
			t.Errorf("%v: %d factories exist, want only the other one", args, factories)
		}
	}
}

func TestCommandsWithoutANamePrefixUseTheOnlyFactoryOfTheFolder(t *testing.T) {
	for _, args := range [][]string{{"factory-folder"}, {"factory-folder", "--check"}, {"factory-folder", "--create"}} {
		code, stdout, stderr, made, factories := inFolderOfPrefixes(t, "", []string{"ex-"}, args...)

		if code != 0 || stdout != made[0]+"\n" || factories != 1 {
			t.Errorf("%v: code %d, stdout %q, stderr %q, %d factories, want 0, %s and 1", args, code, stdout, stderr, factories, made[0])
		}
	}
}

func TestCommandsWithoutANamePrefixNameEveryFactoryWhenNoneIsPlain(t *testing.T) {
	for _, args := range [][]string{{"up"}, {"restart"}, {"down"}, {"status"}, {"config"}, {"factory-folder", "--check"}, {"factory-folder", "--create"}} {
		code, stdout, stderr, made, factories := inFolderOfPrefixes(t, "", []string{"ex-", "no-"}, args...)

		if code != 1 || stdout != "" || factories != 2 {
			t.Errorf("%v: code %d, stdout %q, %d factories, want 1, nothing and 2", args, code, stdout, factories)
		}
		for _, want := range []string{"SFY_HOME=" + made[0], "SFY_HOME=" + made[1]} {
			if !strings.Contains(stderr, want) {
				t.Errorf("%v: stderr %q lacks %q", args, stderr, want)
			}
		}
	}
}

func TestTheUserHookStaysSilentInAFolderWithSeveralFactoriesWithAPrefix(t *testing.T) {
	code, stdout, stderr, _, _ := inFolderOfPrefixes(t, "", []string{"ex-", "no-"}, "hook", "--user", "turn-ended")

	if code != 0 || stdout != "" || stderr != "" {
		t.Errorf("code %d, stdout %q, stderr %q, want 0 and nothing", code, stdout, stderr)
	}
}

func TestFactoryFolderCreateStillMakesAFactoryBesideAnotherNamePrefix(t *testing.T) {
	code, stdout, stderr, made, factories := inFolderOfPrefixes(t, "no-", []string{"ex-"}, "factory-folder", "--create")

	if code != 0 || strings.TrimSpace(stdout) == made[0] || factories != 2 {
		t.Errorf("code %d, stdout %q, stderr %q, %d factories, want 0, a new folder and 2", code, stdout, stderr, factories)
	}
}

func TestFactoryFolderCreateMakesAFactoryWhereNoneExists(t *testing.T) {
	code, stdout, stderr := inEmptyFolder(t, "factory-folder", "--create")

	if code != 0 {
		t.Fatalf("code %d, stderr %q, want 0", code, stderr)
	}
	folder := strings.TrimSpace(stdout)
	if folder == "" {
		t.Fatal("stdout is empty, want the new factory folder")
	}
	for _, f := range []string{"folder", "name-prefix"} {
		if _, err := os.Stat(filepath.Join(folder, f)); err != nil {
			t.Errorf("factory folder %s lacks %s: %v", folder, f, err)
		}
	}
}

func TestFactoryFolderWithoutCreateFailsWhereNoFactoryExists(t *testing.T) {
	code, stdout, stderr := inEmptyFolder(t, "factory-folder")

	if code != 1 {
		t.Errorf("code %d, want 1", code)
	}
	if stdout != "" {
		t.Errorf("stdout %q, want empty", stdout)
	}
	if !strings.Contains(stderr, "no factory with the name prefix lfy- here") {
		t.Errorf("stderr %q, want the NoFactoryError text", stderr)
	}
}

func TestFactoryFolderCheckExitsWithFourAndPrintsNothingWhereNoFactoryExists(t *testing.T) {
	code, stdout, stderr := inEmptyFolder(t, "factory-folder", "--check")

	if code != 4 || stdout != "" || stderr != "" {
		t.Errorf("code %d, stdout %q, stderr %q, want 4 and nothing", code, stdout, stderr)
	}
}

func TestFactoryFolderCheckWithoutANamePrefixCountsTheDefaultFactoryAsNone(t *testing.T) {
	// A factory in the folder keeps the factories folder present, and another name prefix keeps it out of reach.
	code, stdout, stderr, _, factories := inFolderOfPrefixes(t, "no-", []string{"ex-"}, "factory-folder", "--check")

	if code != 4 || stdout != "" || stderr != "" || factories != 1 {
		t.Errorf("code %d, stdout %q, stderr %q, %d factories, want 4, nothing and 1", code, stdout, stderr, factories)
	}
}

func TestACommandFailsOnABadNamePrefixButHelpAndVersionDoNot(t *testing.T) {
	env := func(k string) string {
		if k == "SFY_NAME_PREFIX" {
			return "EX"
		}
		return ""
	}
	for _, c := range []struct {
		args []string
		code int
	}{{[]string{"status"}, 1}, {[]string{"config"}, 1}, {[]string{"help"}, 0}, {[]string{"--version"}, 0}} {
		var out, errb bytes.Buffer
		a := app{getenv: env, stdout: &out, stderr: &errb}

		code := a.run(c.args)

		if code != c.code {
			t.Errorf("%v: code %d, want %d", c.args, code, c.code)
		}
		if c.code == 1 && !strings.Contains(errb.String(), "SFY_NAME_PREFIX") {
			t.Errorf("%v: stderr %q, want it to name SFY_NAME_PREFIX", c.args, errb.String())
		}
	}
}
