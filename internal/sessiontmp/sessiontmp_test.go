package sessiontmp_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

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

// folderWithFile returns the folder of the session of name, with a file in it.
func folderWithFile(t *testing.T, f sessiontmp.Folders, name string) string {
	t.Helper()
	dir, err := f.For(name)
	if err != nil {
		t.Fatalf("For: %s", err)
	}
	err = os.WriteFile(filepath.Join(dir, "file"), nil, 0o600)
	if err != nil {
		t.Fatalf("WriteFile: %s", err)
	}
	return dir
}

// exists reports whether something is at path.
func exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Lstat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Lstat: %s", err)
	}
	return err == nil
}

// remove sets the folder of the session of name aside and deletes it.
func remove(t *testing.T, f sessiontmp.Folders, name string) {
	t.Helper()
	deletion, err := f.SetAside(name)
	if err != nil {
		t.Fatalf("SetAside: %s", err)
	}
	err = deletion()
	if err != nil {
		t.Fatalf("deletion: %s", err)
	}
}

func TestANameGetsANewFolderWhileItsOldOneWaitsForTheDeletion(t *testing.T) {
	f := folders(t)
	first := folderWithFile(t, f, "worker-t1")

	deletion, err := f.SetAside("worker-t1")
	if err != nil {
		t.Fatalf("SetAside: %s", err)
	}
	second, err := f.For("worker-t1")
	if err != nil {
		t.Fatalf("For: %s", err)
	}

	if second == first || !exists(t, first+".old") {
		t.Errorf("For gave %s and %s.old exists: %t, want a new folder and the old one", second, first, exists(t, first+".old"))
	}
	err = deletion()
	if err != nil {
		t.Fatalf("deletion: %s", err)
	}
	if exists(t, filepath.Join(first+".old", "file")) || !exists(t, second) {
		t.Error("want that the deletion empties the old folder only")
	}
}

func TestAFolderThatIsMadeAgainGoesAfterAMinute(t *testing.T) {
	f := folders(t)
	// The clock is ahead of the file system, so a folder that keeps its own time looks an hour old.
	now := time.Now().Add(time.Hour)
	f.Now = func() time.Time { return now }
	// The ended session's folder is empty, so no emptying dates it.
	ended, err := f.For("worker-t1")
	if err != nil {
		t.Fatalf("For: %s", err)
	}
	running := folderWithFile(t, f, "worker-t2")
	folderWithFile(t, f, "worker-t3")
	remove(t, f, "worker-t1")
	// The ending program makes its folder again.
	err = os.Mkdir(ended, 0o700)
	if err != nil {
		t.Fatalf("Mkdir: %s", err)
	}

	now = now.Add(59 * time.Second)
	err = f.DeleteSetAside()
	if err != nil {
		t.Fatalf("DeleteSetAside: %s", err)
	}

	if !exists(t, ended) || !exists(t, ended+".old") {
		t.Error("a folder beside or with a young .old is gone")
	}

	now = now.Add(2 * time.Second)
	// The end of another session deletes it too.
	remove(t, f, "worker-t3")

	if exists(t, ended) || exists(t, ended+".old") || !exists(t, filepath.Join(running, "file")) {
		t.Error("want that only the folders of the ended session are gone")
	}
}

func TestASessionNeverGetsANameThatIsSetAside(t *testing.T) {
	f := folders(t)
	names := []string{"aaaaaa", "aaaaaa", "bbbbbb"}
	f.NewName = func() string {
		name := names[0]
		names = names[1:]
		return name
	}
	first := folderWithFile(t, f, "worker-t1")
	// A crash after the rename keeps the record.
	err := os.Rename(first, first+".old")
	if err != nil {
		t.Fatalf("Rename: %s", err)
	}

	second, err := f.For("worker-t1")
	if err != nil {
		t.Fatalf("For: %s", err)
	}

	if want := filepath.Join(f.Root, "bbbbbb"); second != want {
		t.Errorf("For gave %s, want %s", second, want)
	}
}

// Two factories that start at the same time both delete every folder that is set aside.
func TestDeleteSetAsideTakesTheSetAsideFoldersOfEveryFactory(t *testing.T) {
	f := folders(t)
	now := time.Now()
	f.Now = func() time.Time { return now }
	other := sessiontmp.Folders{Home: t.TempDir(), Root: f.Root, Now: f.Now}
	kept := folderWithFile(t, f, "worker-t1")
	old := []string{folderWithReadOnlyFolder(t, f, "worker-t2"), folderWithReadOnlyFolder(t, other, "worker-t3")}
	err := f.Sweep(func(name string) bool { return name == "worker-t1" })
	if err != nil {
		t.Fatalf("Sweep: %s", err)
	}
	err = other.Sweep(func(string) bool { return false })
	if err != nil {
		t.Fatalf("Sweep of the other factory: %s", err)
	}

	// The first round empties the folders, and the second one removes them.
	for range 2 {
		second := make(chan error)
		go func() { second <- other.DeleteSetAside() }()
		err = f.DeleteSetAside()

		if err := errors.Join(err, <-second); err != nil {
			t.Fatalf("DeleteSetAside: %s", err)
		}
		if exists(t, filepath.Join(old[0]+".old", "cache")) {
			t.Error("the files stay")
		}
		now = now.Add(2 * time.Minute)
	}
	for _, dir := range old {
		if exists(t, dir+".old") {
			t.Errorf("%s.old stays", dir)
		}
	}
	if !exists(t, kept) {
		t.Error("the folder of the kept session is gone")
	}
}

func TestSweepSetsAsideTheSessionsThatKeepRefuses(t *testing.T) {
	f := folders(t)
	kept := map[string]bool{"worker-t1": true, "worker-t2": false, "review-t2-1": false}
	dirs := map[string]string{}
	for name := range kept {
		dirs[name] = folderWithFile(t, f, name)
	}
	// A folder of another factory, which shares the root, has no record here.
	other := folderWithFile(t, sessiontmp.Folders{Home: t.TempDir(), Root: f.Root}, "worker-t2")

	err := f.Sweep(func(name string) bool { return kept[name] })
	if err != nil {
		t.Fatalf("Sweep: %s", err)
	}

	for name, want := range kept {
		if got := exists(t, dirs[name]); got != want {
			t.Errorf("the folder of %s exists: %t, want %t", name, got, want)
		}
	}
	if !exists(t, other) {
		t.Error("the folder of the other factory is gone")
	}
}

// folderWithReadOnlyFolder returns the folder of the session of name, with a file in a folder of mode 0555.
func folderWithReadOnlyFolder(t *testing.T, f sessiontmp.Folders, name string) string {
	t.Helper()
	dir := folderWithFile(t, f, name)
	readOnly := filepath.Join(dir, "cache", "module")
	err := os.MkdirAll(readOnly, 0o700)
	if err != nil {
		t.Fatalf("MkdirAll: %s", err)
	}
	err = os.WriteFile(filepath.Join(readOnly, "go.mod"), nil, 0o400)
	if err != nil {
		t.Fatalf("WriteFile: %s", err)
	}
	err = os.Chmod(readOnly, 0o555)
	if err != nil {
		t.Fatalf("Chmod: %s", err)
	}
	// A failed test leaves the folder, also under the name with the ending.
	t.Cleanup(func() {
		_ = os.Chmod(readOnly, 0o700)
		_ = os.Chmod(filepath.Join(dir+".old", "cache", "module"), 0o700)
	})
	return dir
}

func TestADeletionTakesAFolderThatHoldsAReadOnlyFolder(t *testing.T) {
	f := folders(t)
	dir := folderWithReadOnlyFolder(t, f, "worker-t1")

	remove(t, f, "worker-t1")

	if exists(t, dir) || exists(t, filepath.Join(dir+".old", "cache")) {
		t.Error("the folder stays")
	}
}

func TestADeletionChangesNothingBehindALink(t *testing.T) {
	f := folders(t)
	dir := folderWithReadOnlyFolder(t, f, "worker-t1")
	outside := t.TempDir()
	file := filepath.Join(outside, "file")
	err := os.WriteFile(file, nil, 0o400)
	if err != nil {
		t.Fatalf("WriteFile: %s", err)
	}
	err = os.Chmod(outside, 0o500)
	if err != nil {
		t.Fatalf("Chmod: %s", err)
	}
	t.Cleanup(func() { _ = os.Chmod(outside, 0o700) })
	// The links lie in the read-only folder, so they are still there when the deletion changes the modes.
	readOnly := filepath.Join(dir, "cache", "module")
	err = errors.Join(
		os.Chmod(readOnly, 0o700),
		os.Symlink(outside, filepath.Join(readOnly, "folder-link")),
		os.Symlink(file, filepath.Join(readOnly, "file-link")),
		os.Chmod(readOnly, 0o555),
	)
	if err != nil {
		t.Fatalf("links in the read-only folder: %s", err)
	}

	remove(t, f, "worker-t1")

	folderAfter, err := os.Stat(outside)
	if err != nil {
		t.Fatalf("Stat of the folder: %s", err)
	}
	fileAfter, err := os.Stat(file)
	if err != nil {
		t.Fatalf("Stat of the file: %s", err)
	}
	if folderAfter.Mode().Perm() != 0o500 || fileAfter.Mode().Perm() != 0o400 {
		t.Errorf("outside are the modes %s and %s, want 0500 and 0400", folderAfter.Mode(), fileAfter.Mode())
	}
}

func TestAFolderThatCannotBeRemovedKeepsItsRecordForALaterTry(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root removes a folder without the write permission")
	}
	f := folders(t)
	folderWithFile(t, f, "worker-t1")
	// The root holds the entry of the session's folder, so the folder cannot leave it.
	err := os.Chmod(f.Root, 0o500)
	if err != nil {
		t.Fatalf("Chmod: %s", err)
	}
	t.Cleanup(func() { _ = os.Chmod(f.Root, 0o700) })

	err = f.Sweep(func(string) bool { return false })

	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("Sweep gave %v, want an error for the missing permission", err)
	}
	if !exists(t, filepath.Join(f.Home, "sessions", "worker-t1", "tmp-folder")) {
		t.Error("the record is gone")
	}
}

// Each row puts a way out of the root in place of a session's folder. No call may delete a file outside the root.
func TestNothingOutsideTheRootIsDeleted(t *testing.T) {
	for name, escape := range map[string]func(f sessiontmp.Folders, dir, outside string) error{
		"the record names another folder": func(f sessiontmp.Folders, _, outside string) error {
			return os.WriteFile(filepath.Join(f.Home, "sessions", "worker-t1", "tmp-folder"), []byte(outside), 0o600)
		},
		"the folder is a link": func(_ sessiontmp.Folders, dir, outside string) error {
			return errors.Join(os.RemoveAll(dir), os.Symlink(outside, dir))
		},
		"the root is a link": func(f sessiontmp.Folders, dir, outside string) error {
			// The folder of the recorded name now lies outside, behind the link.
			same := filepath.Join(outside, filepath.Base(dir))
			return errors.Join(os.Rename(dir, same), os.Remove(f.Root), os.Symlink(outside, f.Root))
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := folders(t)
			dir := folderWithFile(t, f, "worker-t1")
			outside := t.TempDir()
			err := os.Mkdir(filepath.Join(outside, "kept.old"), 0o700)
			if err != nil {
				t.Fatalf("Mkdir: %s", err)
			}
			err = escape(f, dir, outside)
			if err != nil {
				t.Fatalf("escape: %s", err)
			}
			before, err := filepath.Glob(filepath.Join(outside, "*"))
			if err != nil {
				t.Fatalf("Glob: %s", err)
			}

			// Only the link at the root gives an error.
			if deletion, err := f.SetAside("worker-t1"); err == nil {
				_ = deletion()
			}
			_ = f.DeleteSetAside()

			after, err := filepath.Glob(filepath.Join(outside, "*"))
			if err != nil {
				t.Fatalf("Glob after: %s", err)
			}
			if !slices.Equal(before, after) {
				t.Errorf("outside the root are %v, want %v", after, before)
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
