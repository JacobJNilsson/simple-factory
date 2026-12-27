package store_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/store"
)

func TestASavedTextReadsBackWithEveryField(t *testing.T) {
	s := store.Files(t.TempDir())
	want := []store.Text{{
		ID: "0000000000000000001-000001", To: "lead", Kind: "typed", Body: "first\nsecond\n", State: "lost",
		Sends: 3, GivenAt: noon.Add(time.Minute), WaitFrom: noon.Add(2 * time.Minute), LostAt: noon.Add(3 * time.Minute),
		Created: noon, Private: true, Repeat: true, Guarded: true,
	}}
	err := s.SaveText(want[0])
	if err != nil {
		t.Fatalf("SaveText: %s", err)
	}

	got, err := s.Texts("lead")

	if err != nil {
		t.Fatalf("Texts: %s", err)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestASavedTextIsReadableByItsOwnerOnly(t *testing.T) {
	dir := t.TempDir()
	s := store.Files(dir)

	err := s.SaveText(store.Text{ID: "1", To: "lead"})

	if err != nil {
		t.Fatalf("SaveText: %s", err)
	}
	info, err := os.Stat(filepath.Join(dir, "outbox", "lead", "1.json"))
	if err != nil {
		t.Fatalf("Stat: %s", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o, want 600", info.Mode().Perm())
	}
}

func TestTextsReturnsTheStoredTextsOrderedByID(t *testing.T) {
	dir := t.TempDir()
	s := store.Files(dir)
	// The file of "1-2" sorts before the file of "1", so the order of the file names is not the order of the ids.
	saveTexts(t, s, "2", "1-2", "1")
	// A save that a crash stopped leaves its temporary file behind.
	err := os.WriteFile(filepath.Join(dir, "outbox", "lead", ".tmp-1"), []byte("{"), 0o600)
	if err != nil {
		t.Fatalf("WriteFile: %s", err)
	}

	got, err := s.Texts("lead")

	if err != nil {
		t.Fatalf("Texts: %s", err)
	}
	want := []store.Text{{ID: "1", To: "lead"}, {ID: "1-2", To: "lead"}, {ID: "2", To: "lead"}}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

// DropTexts can remove a file after Texts read the folder. A link to no file stands for such a file.
func TestTextsSkipsAFileThatIsGone(t *testing.T) {
	dir := t.TempDir()
	s := store.Files(dir)
	saveTexts(t, s, "1")
	err := os.Symlink("gone", filepath.Join(dir, "outbox", "lead", "2.json"))
	if err != nil {
		t.Fatalf("Symlink: %s", err)
	}

	got, err := s.Texts("lead")

	if err != nil {
		t.Fatalf("Texts: %s", err)
	}
	want := []store.Text{{ID: "1", To: "lead"}}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

// saveTexts stores one text to the lead for each id, with no other field set.
func saveTexts(t *testing.T, s store.Store, ids ...string) {
	t.Helper()
	for _, id := range ids {
		err := s.SaveText(store.Text{ID: id, To: "lead"})
		if err != nil {
			t.Fatalf("SaveText: %s", err)
		}
	}
}

func TestDropTextsRemovesTheNamedTextsAndSkipsAMissingID(t *testing.T) {
	s := store.Files(t.TempDir())
	saveTexts(t, s, "1", "2")

	err := s.DropTexts("lead", []string{"missing", "1"})

	if err != nil {
		t.Fatalf("DropTexts: %s", err)
	}
	got, err := s.Texts("lead")
	if err != nil {
		t.Fatalf("Texts: %s", err)
	}
	want := []store.Text{{ID: "2", To: "lead"}}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestTheTextMethodsRefuseANameThatLeavesTheFolder(t *testing.T) {
	tests := []struct {
		name string
		call func(store.Store) error
	}{
		{"Texts with a bad agent", func(s store.Store) error {
			_, err := s.Texts("../lead")
			return err
		}},
		{"SaveText with a bad agent", func(s store.Store) error { return s.SaveText(store.Text{ID: "1", To: "../lead"}) }},
		{"SaveText with a bad id", func(s store.Store) error { return s.SaveText(store.Text{ID: "../1", To: "lead"}) }},
		{"DropTexts with a bad agent", func(s store.Store) error { return s.DropTexts("../lead", []string{"1"}) }},
		{"DropTexts with a bad id", func(s store.Store) error { return s.DropTexts("lead", []string{"../1"}) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.call(store.Files(t.TempDir()))

			if err == nil {
				t.Fatal("got no error")
			}
		})
	}
}
