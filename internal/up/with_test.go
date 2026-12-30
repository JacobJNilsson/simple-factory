package up

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
)

// sharedSets returns a user home, a working folder, and the base folders team and mine, which both set max_workers.
func sharedSets(t *testing.T) (home, work, team, mine string) {
	t.Helper()
	// The path of the factory's socket must stay short, so the home folder is not below t.TempDir.
	home, err := os.MkdirTemp("", "w")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	work, team, mine = filepath.Join(home, "acme"), filepath.Join(home, "team"), filepath.Join(home, "mine")
	writeTestFile(t, filepath.Join(work, "README"), "")
	writeTestFile(t, filepath.Join(team, "config.toml"), "max_workers = 4\nreview_rounds = 5\n")
	writeTestFile(t, filepath.Join(mine, "config.toml"), "max_workers = 3\n")
	return home, work, team, mine
}

// upWith runs the factory choice of sfy up in the folder work with the folders of --with, and returns the factory folder.
func upWith(home, work string, note io.Writer, with ...string) (string, error) {
	env, err := factoryEnv(factoryTestEnv(home, ""), func() (string, error) { return work, nil }, note, true, with...)
	if err != nil {
		return "", err
	}
	return env("SFY_HOME"), nil
}

func TestWithStartsANewFactoryWithTheFlagAboveTheKey(t *testing.T) {
	home, work, _, mine := sharedSets(t)
	machine := filepath.Join(home, ".sfy", "config.toml")
	writeTestFile(t, machine, "with = [\"~/team\"]\n")

	state, err := upWith(home, work, io.Discard, mine)
	if err != nil {
		t.Fatal(err)
	}

	cfg, err := config.LoadFactory(state, home)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxWorkers != 3 || cfg.ReviewRounds != 5 {
		t.Errorf("max_workers %d, review_rounds %d, want 3 from the flag and 5 from the key", cfg.MaxWorkers, cfg.ReviewRounds)
	}

	// The factory exists now, so a new folder in the key does not reach it.
	writeTestFile(t, filepath.Join(home, "late", "config.toml"), "review_rounds = 7\n")
	writeTestFile(t, machine, "with = [\"~/late\"]\n")
	_, err = upWith(home, work, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err = config.LoadFactory(state, home)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ReviewRounds != 5 {
		t.Errorf("review_rounds %d, want 5, because the key counts only for a new factory", cfg.ReviewRounds)
	}
}

func TestWithAddsOnlyAMissingFolderToAFactory(t *testing.T) {
	home, work, team, mine := sharedSets(t)
	state, err := upWith(home, work, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(state, config.BasesFile)
	writeTestFile(t, file, "# shared\n"+team)

	for range 2 {
		_, err := upWith(home, work, io.Discard, team, mine)
		if err != nil {
			t.Fatal(err)
		}

		got, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if want := "# shared\n" + team + "\n" + mine + "\n"; string(got) != want {
			t.Fatalf("bases %q, want %q", got, want)
		}
	}
}

func TestWithSaysThatARunningProcessNeedsARestart(t *testing.T) {
	home, work, _, mine := sharedSets(t)
	state, err := upWith(home, work, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "unix", socket(state))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var note bytes.Buffer

	_, err = upWith(home, work, &note, mine)
	if err != nil {
		t.Fatal(err)
	}

	got := note.String()
	want := "sfy: the sfy process runs already, so the new settings apply after sfy restart.\n"
	if got != want {
		t.Errorf("note %q, want %q", got, want)
	}
}

func TestWithRefusesABadFolderBeforeItCreatesTheFactory(t *testing.T) {
	home, work, team, _ := sharedSets(t)
	gone := filepath.Join(home, "gone")
	tests := []struct {
		name, key, flag, dir string
	}{
		{"a missing folder of the flag", "", gone, gone},
		{"a group writable folder of the key", "with = [\"~/team\"]\n", "", team},
	}
	err := os.Chmod(team, 0o770)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			writeTestFile(t, filepath.Join(home, ".sfy", "config.toml"), tc.key)
			var with []string
			if tc.flag != "" {
				with = []string{tc.flag}
			}

			_, err := upWith(home, work, io.Discard, with...)

			var refused *config.RefusedBaseError
			if !errors.As(err, &refused) || refused.Dir != tc.dir {
				t.Fatalf("error %v, want a RefusedBaseError for %s", err, tc.dir)
			}
			_, err = os.Stat(config.FactoriesDir(home))
			if !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("stat of the factories folder: %v, want none", err)
			}
		})
	}
}
