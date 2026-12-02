package safegit_test

// Status compares a worktree with a commit from a scratch repo in sfy's own folder.
// It reads no config of the repo, starts no git in a submodule, changes no file of the repo and leaves no scratch repo behind.

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/safegit"
)

// statusRepo returns a factory folder, a Runner in it, a main checkout whose first commit has data.txt, and a detached worktree of that commit.
func statusRepo(t *testing.T) (home string, r *safegit.Runner, main, worktree string) {
	t.Helper()
	t.Setenv("HOME", tempDir(t))
	t.Setenv("XDG_CONFIG_HOME", tempDir(t))
	home = tempDir(t)
	main = tempDir(t)
	git(t, main, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(main, "data.txt"), "committed\n", 0o600)
	git(t, main, "add", "data.txt")
	git(t, main, "commit", "-q", "-m", "start")
	return home, safegit.New(home), main, addWorktree(t, main, "wt")
}

func TestStatusReadsNoFilterFromTheReposConfig(t *testing.T) {
	_, r, main, worktree := statusRepo(t)
	writeFile(t, filepath.Join(main, ".gitattributes"), "data.txt filter=probe\n", 0o600)
	git(t, main, "add", ".gitattributes")
	git(t, main, "commit", "-q", "-m", "attributes")
	git(t, worktree, "checkout", "-q", "--detach", "main")
	git(t, main, "config", "filter.probe.clean", "echo committed")
	writeFile(t, filepath.Join(worktree, "data.txt"), "local\n", 0o600)
	// With the repo's filter, git sees no change. The git helper fails the test on a difference.
	git(t, worktree, "diff", "--quiet")

	dirty, err := r.Status(find(t, main), worktree, revParse(t, main, "refs/heads/main"))

	if err != nil || !dirty {
		t.Errorf("Status = %v, %v, want true, nil", dirty, err)
	}
}

// addSubmodule commits a submodule entry at sub in main, checks it out in worktree and returns the new commit.
// The entry points at main's own first commit, so the fixture needs no second repo.
func addSubmodule(t *testing.T, main, worktree string) string {
	t.Helper()
	start := revParse(t, main, "refs/heads/main")
	git(t, main, "update-index", "--add", "--cacheinfo", "160000,"+start+",sub")
	git(t, main, "commit", "-q", "-m", "submodule")
	git(t, worktree, "checkout", "-q", "--detach", "main")
	return revParse(t, main, "refs/heads/main")
}

func TestStatusSeesAPopulatedSubmoduleWithoutGitInside(t *testing.T) {
	_, r, main, worktree := statusRepo(t)
	tip := addSubmodule(t, main, worktree)
	// A git link that leads nowhere makes any git call inside the submodule fail.
	writeFile(t, filepath.Join(worktree, "sub", ".git"), "gitdir: "+filepath.Join(tempDir(t), "missing")+"\n", 0o600)

	dirty, err := r.Status(find(t, main), worktree, tip)

	if err != nil || !dirty {
		t.Errorf("Status = %v, %v, want true, nil", dirty, err)
	}
}

func TestStatusFindsAnUnpopulatedSubmoduleClean(t *testing.T) {
	_, r, main, worktree := statusRepo(t)
	tip := addSubmodule(t, main, worktree)

	dirty, err := r.Status(find(t, main), worktree, tip)

	if err != nil || dirty {
		t.Errorf("Status = %v, %v, want false, nil", dirty, err)
	}
}

// snapshot returns the content of the worktree's index and the names of the loose objects and packs of the repo main.
func snapshot(t *testing.T, main string) []string {
	t.Helper()
	index, err := os.ReadFile(filepath.Join(main, ".git", "worktrees", "wt", "index"))
	if err != nil {
		t.Fatal(err)
	}
	objects, err := filepath.Glob(filepath.Join(main, ".git", "objects", "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	return append(objects, string(index))
}

func TestStatusChangesNoRepoFileAndLeavesNoScratchRepo(t *testing.T) {
	for _, c := range []struct {
		name    string
		tip     string
		wantErr bool
	}{
		{"a status", "", false},
		{"a failed status", "0000000000000000000000000000000000000001", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			home, r, main, worktree := statusRepo(t)
			writeFile(t, filepath.Join(worktree, "data.txt"), "local\n", 0o600)
			writeFile(t, filepath.Join(worktree, "new.txt"), "new\n", 0o600)
			tip := c.tip
			if tip == "" {
				tip = revParse(t, main, "refs/heads/main")
			}
			before := snapshot(t, main)

			_, err := r.Status(find(t, main), worktree, tip)

			if (err != nil) != c.wantErr {
				t.Fatalf("Status error = %v, want an error: %v", err, c.wantErr)
			}
			if after := snapshot(t, main); !slices.Equal(before, after) {
				t.Errorf("the index or the objects changed:\nbefore %q\nafter  %q", before, after)
			}
			if left, _ := os.ReadDir(safegit.Folder(home)); len(left) > 0 {
				t.Errorf("sfy's git folder holds %d entries, want none", len(left))
			}
		})
	}
}
