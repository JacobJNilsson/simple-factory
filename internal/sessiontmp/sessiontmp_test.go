package sessiontmp_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/sessiontmp"
)

func folders(t *testing.T) sessiontmp.Folders {
	t.Helper()
	return sessiontmp.Folders{Home: t.TempDir(), Root: filepath.Join(t.TempDir(), "tmp")}
}

func TestEachSessionGetsAPrivateFolderBelowTheRootWithARecord(t *testing.T) {
	f := folders(t)

	taken := map[string]bool{}
	for _, name := range []string{"worker-t1", "review-t1-1"} {
		dir, err := f.For(name)
		if err != nil {
			t.Fatalf("For: %s", err)
		}
		taken[dir] = true

		st, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("Stat: %s", err)
		}
		record, err := os.ReadFile(filepath.Join(f.Home, "sessions", name, "tmp-folder"))
		if err != nil {
			t.Fatalf("ReadFile: %s", err)
		}
		if !st.IsDir() || st.Mode().Perm() != 0o700 || filepath.Dir(dir) != f.Root || string(record) != dir {
			t.Errorf("%s: folder %s with mode %s and record %q, want a 0700 folder below %s and its path", name, dir, st.Mode(), record, f.Root)
		}
	}
	if len(taken) != 2 {
		t.Errorf("the two sessions got the folders %v, want two", taken)
	}
}

func TestASessionThatAsksAgainKeepsItsFolder(t *testing.T) {
	for name, between := range map[string]func(dir string) error{
		"the folder is there":        func(string) error { return nil },
		"someone removed the folder": os.Remove,
	} {
		t.Run(name, func(t *testing.T) {
			f := folders(t)
			first, err := f.For("worker-t1")
			if err != nil {
				t.Fatalf("For: %s", err)
			}
			err = between(first)
			if err != nil {
				t.Fatalf("between: %s", err)
			}

			again, err := f.For("worker-t1")
			if err != nil {
				t.Fatalf("For again: %s", err)
			}

			st, err := os.Stat(again)
			if err != nil {
				t.Fatalf("Stat: %s", err)
			}
			if again != first || !st.IsDir() {
				t.Errorf("folder %s, want the folder %s", again, first)
			}
		})
	}
}

func TestARootThatIsALinkGivesAnErrorThatNamesIt(t *testing.T) {
	f := folders(t)
	err := os.Symlink(t.TempDir(), f.Root)
	if err != nil {
		t.Fatalf("Symlink: %s", err)
	}

	dir, err := f.For("worker-t1")

	var notFolder *sessiontmp.NotFolderError
	if !errors.As(err, &notFolder) || notFolder.Path != f.Root {
		t.Errorf("For gave %q and %v, want an error that names %s", dir, err, f.Root)
	}
}
