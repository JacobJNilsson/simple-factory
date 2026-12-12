package up

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/process"
)

// longHome returns a home whose socket path is over every platform limit.
func longHome(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), strings.Repeat("a", 120))
}

func TestServeWritesAFatalStartupErrorToTheLog(t *testing.T) {
	home := longHome(t)
	env := func(k string) string {
		if k == "SFY_HOME" {
			return home
		}
		return ""
	}

	err := Serve(context.Background(), env, &bytes.Buffer{}, "")

	var perr *socketPathError
	if !errors.As(err, &perr) {
		t.Fatalf("got %v", err)
	}
	log, rerr := os.ReadFile(filepath.Join(home, logName))
	if rerr != nil || len(log) == 0 {
		t.Fatalf("log %q, %v", log, rerr)
	}
}

func TestUpRefusesALongSocketPathBeforeItStartsAnything(t *testing.T) {
	home := longHome(t)
	env := func(k string) string {
		if k == "SFY_HOME" {
			return home
		}
		return ""
	}

	err := Command(nil, env, &bytes.Buffer{}, io.Discard, Mode{})

	var perr *socketPathError
	if !errors.As(err, &perr) || perr.max != socketPathLimit()-1 {
		t.Fatalf("got %v", err)
	}
	if _, serr := os.Stat(home); serr == nil {
		t.Fatal("up created the home before it checked the path")
	}
}

func TestSessionHarnessesNamesEachHarnessOfTheDefaultProcessOnce(t *testing.T) {
	got := sessionHarnesses(process.Default())

	if want := []string{"claude"}; !slices.Equal(got, want) {
		t.Fatalf("harnesses %q, want %q", got, want)
	}
}

func TestCheckerHidesThePrivateFolderOfEveryFactory(t *testing.T) {
	userHome := t.TempDir()
	other := filepath.Join(config.FactoriesDir(userHome), "other")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	p := parts{home: home, cfg: config.Config{DenyRead: []string{"~/.ssh"}}}

	r := checker(context.Background(), p, userHome)

	for _, want := range []string{
		filepath.Join(home, "private"),
		filepath.Join(userHome, ".sfy", "private"),
		filepath.Join(other, "private"),
	} {
		if !slices.Contains(r.Hidden, want) || !slices.Contains(r.Sandbox.DenyRead, want) {
			t.Errorf("checker hides %v and denies %v, want both to hold %s", r.Hidden, r.Sandbox.DenyRead, want)
		}
	}
}

func TestEnsureFolderLeavesAFolderThatOnlyTheUserCanOpen(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(t *testing.T, dir string)
		wantErr bool
	}{
		{name: "missing", prepare: func(*testing.T, string) {}},
		{name: "wide mode", prepare: func(t *testing.T, dir string) {
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "file", wantErr: true, prepare: func(t *testing.T, dir string) {
			if err := os.WriteFile(dir, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "link to a folder", wantErr: true, prepare: func(t *testing.T, dir string) {
			if err := os.Symlink(t.TempDir(), dir); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			dir := filepath.Join(home, "private")
			tt.prepare(t, dir)

			err := ensureFolder(dir)

			var perr *ownFolderError
			if tt.wantErr {
				if !errors.As(err, &perr) {
					t.Fatalf("ensureFolder = %v, want an ownFolderError", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			st, err := os.Lstat(dir)
			if err != nil {
				t.Fatal(err)
			}
			if !st.IsDir() || st.Mode().Perm() != 0o700 {
				t.Errorf("private folder mode = %v, want a folder with mode 0700", st.Mode())
			}
		})
	}
}

func TestServeStopsWhenItsOwnFolderIsALink(t *testing.T) {
	for _, name := range []string{"private", "git"} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			if err := os.Symlink(t.TempDir(), filepath.Join(home, name)); err != nil {
				t.Fatal(err)
			}
			env := func(k string) string {
				if k == "SFY_HOME" {
					return home
				}
				return ""
			}

			err := Serve(context.Background(), env, &bytes.Buffer{}, "")

			var perr *ownFolderError
			if !errors.As(err, &perr) {
				t.Fatalf("Serve = %v, want an ownFolderError", err)
			}
			if _, serr := os.Stat(socket(home)); serr == nil {
				t.Error("Serve opened the socket")
			}
		})
	}
}

func TestClearGitFolderRemovesWhatAnEarlierProcessLeft(t *testing.T) {
	home := t.TempDir()
	old := filepath.Join(home, "git", "old", "file")
	if err := os.MkdirAll(filepath.Dir(old), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	err := clearGitFolder(home)

	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(home, "git"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("git folder holds %v, %v, want no entries", entries, err)
	}
}

func TestCheckSocketPathAllowsOneByteUnderTheLimit(t *testing.T) {
	limit := socketPathLimit()

	if err := checkSocketPath(strings.Repeat("a", limit-1)); err != nil {
		t.Fatal(err)
	}
	if err := checkSocketPath(strings.Repeat("a", limit)); err == nil {
		t.Fatal("a path at the limit must fail")
	}
}
