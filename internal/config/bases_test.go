// A factory folder's bases file names the layers below the factory folder, lowest first.
// A line that sfy refuses fails the load with the file and the line.
package config_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
)

// baseFactory makes a factory with a working folder and two empty base folders, and lists no base yet.
func baseFactory(t *testing.T) (home, state, work, first, second string) {
	t.Helper()
	home = userHome(t)
	work = mkdir(t, home, "acme")
	return home, walkFactory(t, home, work), work, mkdir(t, home, "first"), mkdir(t, home, "second")
}

func writeBases(t *testing.T, dir string, lines ...string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, config.BasesFile), strings.Join(lines, "\n")+"\n")
}

func TestBasesGivesTheListedFoldersInFileOrder(t *testing.T) {
	home, state, _, first, second := baseFactory(t)
	writeBases(t, state, "# defaults", "", "  "+second+"/  ", "\t# indented comment", first)

	got, err := config.Bases(state, home)

	if want := []string{second, first}; err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("bases %v, %v, want %v", got, err, want)
	}
}

func TestBasesWithoutAFileGivesNone(t *testing.T) {
	home, state, _, _, _ := baseFactory(t)

	got, err := config.Bases(state, home)

	if err != nil || len(got) != 0 {
		t.Fatalf("bases %v, %v, want none", got, err)
	}
}

func TestBasesRefusesALineAndNamesIt(t *testing.T) {
	home, state, work, base, _ := baseFactory(t)
	file := filepath.Join(home, "file")
	writeFile(t, file, "")
	open, closed := mkdir(t, home, "open"), mkdir(t, home, "closed")
	for dir, mode := range map[string]os.FileMode{open: 0o775, closed: 0} {
		if err := os.Chmod(dir, mode); err != nil {
			t.Fatal(err)
		}
	}
	uid := os.Geteuid()
	cases := []struct {
		name   string
		lines  []string
		uid    int
		line   int
		reason string
		// Root passes the access check of every folder.
		skipAsRoot bool
	}{
		{"a relative path", []string{"first"}, uid, 1, "not an absolute path", false},
		{"a tilde path", []string{"~/x"}, uid, 1, "not an absolute path", false},
		{"a missing folder", []string{filepath.Join(home, "gone")}, uid, 1, "does not exist", false},
		{"a path below a file", []string{filepath.Join(file, "x")}, uid, 1, "not a directory", false},
		{"a file", []string{file}, uid, 1, "is not a folder", false},
		{"a group writable folder", []string{open}, uid, 1, "mode 0775 lets group or others write", false},
		{"a folder of another user", []string{base}, uid + 1, 1, fmt.Sprintf("owned by uid %d, and sfy runs as uid %d", uid, uid+1), false},
		{"a folder without access", []string{closed}, uid, 1, "the user cannot read and search it", true},
		{"the factory folder", []string{state}, uid, 1, "is the factory folder", false},
		{"a folder listed twice", []string{base, base + "/"}, uid, 2, "is listed twice", false},
		{"the machine folder", []string{filepath.Join(home, ".sfy")}, uid, 1, "is also an override of this factory", false},
		{"the override of the working folder", []string{mkdir(t, work, ".sfy")}, uid, 1, "is also an override of this factory", false},
		{"the local layer", []string{mkdir(t, state, config.LocalLayer)}, uid, 1, "is the local layer", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.skipAsRoot && uid == 0 {
				t.Skip("root can read every folder")
			}
			writeBases(t, state, c.lines...)

			_, err := config.BasesAs(state, home, c.uid)

			var bad *config.BaseError
			if !errors.As(err, &bad) || bad.File != filepath.Join(state, config.BasesFile) || bad.Line != c.line || bad.Reason != c.reason {
				t.Fatalf("got %v, want line %d refused: %s", err, c.line, c.reason)
			}
		})
	}
}

func TestLayersPutsTheBasesOfTheFactoryFolderAloneBelowIt(t *testing.T) {
	home, state, work, first, second := baseFactory(t)
	writeBases(t, state, first, second)
	writeBases(t, first, mkdir(t, home, "third"))
	machine, override, local := filepath.Join(home, ".sfy"), mkdir(t, work, ".sfy"), mkdir(t, state, config.LocalLayer)

	got, err := config.Layers(state, home)

	if want := []string{first, second, state, machine, override, local}; err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("layers %v, %v, want %v", got, err, want)
	}
}

func TestIgnoredBasesListsTheBasesFilesThatSfyReadsPast(t *testing.T) {
	const named = ".sfy/factories/acme"
	// Each folder is a path below the user's home. The named factory lists the folder first as its base.
	cases := []struct {
		name    string
		factory string
		// files are the folders that get a bases file, with the mode mode.
		files []string
		mode  os.FileMode
		want  []string
	}{
		{
			"a base, the working folder's override and the local layer, in layer order", named,
			[]string{named + "/local", "acme/.sfy", "first"}, 0o700,
			[]string{"first", "acme/.sfy", named + "/local"},
		},
		{"the machine folder under a named factory", named, []string{".sfy"}, 0o700, nil},
		{"the default factory's own file", ".sfy", []string{".sfy"}, 0o700, nil},
		{"a skipped override", named, []string{"acme/.sfy"}, 0o775, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home, state, _, first, _ := baseFactory(t)
			writeBases(t, state, first)
			for _, folder := range c.files {
				dir := mkdir(t, home, folder)
				writeBases(t, dir)
				if err := os.Chmod(dir, c.mode); err != nil {
					t.Fatal(err)
				}
			}
			var want []string
			for _, folder := range c.want {
				want = append(want, filepath.Join(home, folder, config.BasesFile))
			}

			got, err := config.IgnoredBases(filepath.Join(home, c.factory), home)

			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("ignored %v, %v, want %v", got, err, want)
			}
		})
	}
}

func TestLoadFactoryPutsALaterBaseAndTheFactoryFolderOverABase(t *testing.T) {
	home, state, _, first, second := baseFactory(t)
	writeBases(t, state, first, second)
	writeFile(t, filepath.Join(first, "config.toml"), "max_workers = 2\nreview_rounds = 5\n")
	writeFile(t, filepath.Join(first, "config.d", "10-a.toml"), "resend_minutes = 7\n")
	writeFile(t, filepath.Join(second, "config.toml"), "max_workers = 3\n")
	writeFile(t, filepath.Join(state, "config.toml"), "review_rounds = 6\n")

	cfg, err := config.LoadFactory(state, home)

	if err != nil || cfg.MaxWorkers != 3 || cfg.ReviewRounds != 6 || cfg.ResendMinutes != 7 {
		t.Fatalf("max_workers %d review_rounds %d resend_minutes %d, %v, want 3, 6 and 7", cfg.MaxWorkers, cfg.ReviewRounds, cfg.ResendMinutes, err)
	}
}
