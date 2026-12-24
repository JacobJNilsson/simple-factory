package share_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/share"
)

// fixture makes a folder with one file for each thing that Read accepts or refuses, and makes it the home folder.
func fixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	for _, folder := range []string{"folder", "sub", "secret"} {
		if err := os.Mkdir(filepath.Join(dir, folder), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		"good.md": "five\n", "sub/good.md": "other\n", "secret/notes.md": "hidden\n", "settings.json": "{}",
		".credentials.json": "{}", ".env.local": "A=1", "server.pem": "pem",
		"big.bin": strings.Repeat("a", share.MaxSize+1),
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{"link.md": "good.md", "alias": "secret"} {
		if err := os.Symlink(filepath.Join(dir, target), filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestReadReturnsTheNameAndBytesOfEachFile(t *testing.T) {
	dir := fixture(t)

	got, err := share.Read([]string{filepath.Join(dir, "good.md")}, []string{filepath.Join(dir, "secret")})
	if err != nil {
		t.Fatalf("Read: %s", err)
	}

	want := []share.File{{Name: "good.md", Data: []byte("five\n")}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestReadRefusesAFile(t *testing.T) {
	dir := fixture(t)
	tests := []struct {
		name, path, denied, reason string
	}{
		{name: "missing", path: "none.md", reason: "no such file or directory"},
		{name: "folder", path: "folder", reason: "it is a folder"},
		{name: "symbolic link", path: "link.md", reason: "it is a symbolic link"},
		{name: "pipe", path: "pipe", reason: "it is not a regular file"},
		{name: "too large", path: "big.bin", reason: "it is larger than 1 MiB"},
		{name: "in a denied folder", path: "secret/notes.md", denied: "~/secret", reason: "workers may not read " + dir + "/secret"},
		{name: "a denied file", path: "settings.json", denied: dir + "/settings.json", reason: "workers may not read " + dir + "/settings.json"},
		{name: "under a link to a denied folder", path: "alias/notes.md", denied: dir + "/secret", reason: "workers may not read " + dir + "/secret"},
		{name: "in a denied link to a folder", path: "secret/notes.md", denied: dir + "/alias", reason: "workers may not read " + dir + "/alias"},
		{name: "sign-in token", path: ".credentials.json", reason: "its name marks a credential file"},
		{name: "environment file", path: ".env.local", reason: "its name marks a credential file"},
		{name: "key suffix", path: "server.pem", reason: "its name marks a credential file"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.path)

			files, err := share.Read([]string{path}, []string{tc.denied})

			var refusal *share.RefusedError
			if !errors.As(err, &refusal) || refusal.Path != path || !strings.HasSuffix(refusal.Reason, tc.reason) {
				t.Errorf("err = %v, want a refusal of %s with %q", err, path, tc.reason)
			}
			if files != nil {
				t.Errorf("Read returned %d files", len(files))
			}
		})
	}
}

func TestReadNamesEveryRefusedFileAndReturnsNone(t *testing.T) {
	dir := fixture(t)
	good, other, folder := filepath.Join(dir, "good.md"), filepath.Join(dir, "sub", "good.md"), filepath.Join(dir, "folder")

	files, err := share.Read([]string{good, other, folder}, nil)

	want := good + ": another file of this call has the name good.md\n" +
		other + ": another file of this call has the name good.md\n" +
		folder + ": it is a folder"
	got := fmt.Sprint(err)
	if got != want {
		t.Errorf("err = %s, want:\n%s", got, want)
	}
	if files != nil {
		t.Errorf("Read returned %d files", len(files))
	}
}
