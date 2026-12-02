package workspace_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/task"
	"github.com/JacobJNilsson/simple-factory/internal/workspace"
)

// RemoveClones finds each folder below a no-repo task's workspace that holds a .git entry, follows no links, and keeps every clone it finds.
func TestRemoveClonesKeepsEveryCloneItFinds(t *testing.T) {
	tests := []struct {
		name string
		// paths builds the workspace. A path that ends in "/" is a folder.
		// A path that ends in "@" is a link to a folder outside that holds .git.
		// Any other path is a file. A nil paths leaves the workspace folder missing.
		paths []string
		want  []string
	}{
		{name: "a plan only", paths: []string{"plan.md"}, want: nil},
		{name: "a .git folder", paths: []string{"repo/.git/"}, want: []string{"repo"}},
		{name: "a deep .git file", paths: []string{"a/b/repo/.git"}, want: []string{"a/b/repo"}},
		{name: "a .git link", paths: []string{"repo/.git@"}, want: []string{"repo"}},
		{name: "a clone inside a clone", paths: []string{"outer/.git/", "outer/inner/.git/"}, want: []string{"outer"}},
		{name: "a .git at the root", paths: []string{".git/", "repo/.git/"}, want: nil},
		{name: "a link to a clone", paths: []string{"linked@"}, want: nil},
		{name: "a missing workspace", paths: nil, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			root := filepath.Join(home, "work", "t1")
			build(t, root, tt.paths)
			before := tree(t, root)

			kept, err := workspace.New(home).RemoveClones(task.Task{ID: "t1"})
			if err != nil {
				t.Fatal(err)
			}

			var want []string
			for _, p := range tt.want {
				want = append(want, filepath.Join(root, p))
			}
			if !slices.Equal(kept, want) {
				t.Fatalf("kept %v, want %v", kept, want)
			}
			if after := tree(t, root); !slices.Equal(after, before) {
				t.Fatalf("the workspace changed from %v to %v", before, after)
			}
		})
	}
}

// build makes root and the paths below it, in the notation of the paths field above. It makes nothing for nil paths.
func build(t *testing.T, root string, paths []string) {
	t.Helper()
	if paths == nil {
		return
	}
	outside := t.TempDir()
	if err := os.Mkdir(filepath.Join(outside, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		full := filepath.Join(root, strings.TrimSuffix(p, "@"))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		var err error
		switch {
		case strings.HasSuffix(p, "/"):
			err = os.MkdirAll(full, 0o700)
		case strings.HasSuffix(p, "@"):
			err = os.Symlink(outside, full)
		default:
			err = os.WriteFile(full, []byte("x"), 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// tree lists every path below root without following links, so a test sees whether a call removed a file. A missing root gives nil.
func tree(t *testing.T, root string) []string {
	t.Helper()
	var paths []string
	err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		paths = append(paths, path)
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return paths
}
