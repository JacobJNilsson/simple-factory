package safegit_test

// Find names a repo's folders from files alone, and Worktree accepts only a git link that points into the trusted repo's worktrees folder and back.

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/safegit"
)

// tempDir returns a new empty folder with its links resolved, so that a test can compare it with Find's paths.
func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// git runs git in dir with no global or system config, so the operator's settings cannot change a fixture.
func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "git", args...)
	cmd.Dir = dir
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.com", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.com")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// newRepo makes a main checkout with one commit and returns its folder.
func newRepo(t *testing.T) string {
	t.Helper()
	main := tempDir(t)
	git(t, main, "init", "-q", "-b", "main")
	git(t, main, "commit", "-q", "--allow-empty", "-m", "start")
	return main
}

// addWorktree adds a linked worktree of main at a new folder named name and returns that folder.
func addWorktree(t *testing.T, main, name string) string {
	t.Helper()
	dir := filepath.Join(tempDir(t), name)
	git(t, main, "worktree", "add", "-q", "--detach", dir)
	return dir
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestFindNamesTheFoldersOfARepo(t *testing.T) {
	cases := []struct {
		name string
		// setup returns the folder to search, the repo that Find must return, and the repo's main root.
		setup func(t *testing.T) (folder string, want safegit.Repo, mainRoot string)
	}{
		{"a main checkout", func(t *testing.T) (string, safegit.Repo, string) {
			main := newRepo(t)
			return main, safegit.Repo{Root: main, Dir: main + "/.git", Common: main + "/.git"}, main
		}},
		{"a main checkout with a commondir file", func(t *testing.T) (string, safegit.Repo, string) {
			main := newRepo(t)
			write(t, main+"/.git/commondir", tempDir(t)+"\n")
			return main, safegit.Repo{Root: main, Dir: main + "/.git", Common: main + "/.git"}, main
		}},
		{"a subfolder", func(t *testing.T) (string, safegit.Repo, string) {
			main := newRepo(t)
			if err := os.Mkdir(main+"/sub", 0o700); err != nil {
				t.Fatal(err)
			}
			return main + "/sub", safegit.Repo{Root: main, Dir: main + "/.git", Common: main + "/.git"}, main
		}},
		{"a linked worktree", func(t *testing.T) (string, safegit.Repo, string) {
			main := newRepo(t)
			wt := addWorktree(t, main, "wt")
			return wt, safegit.Repo{Root: wt, Dir: main + "/.git/worktrees/wt", Common: main + "/.git"}, main
		}},
		{"a submodule", func(t *testing.T) (string, safegit.Repo, string) {
			main, inner := newRepo(t), newRepo(t)
			git(t, main, "-c", "protocol.file.allow=always", "submodule", "add", "-q", inner, "sub")
			sub := main + "/sub"
			return sub, safegit.Repo{Root: sub, Dir: main + "/.git/modules/sub", Common: main + "/.git/modules/sub"}, sub
		}},
		{"a bare repo", func(t *testing.T) (string, safegit.Repo, string) {
			bare := tempDir(t) + "/bare.git"
			git(t, filepath.Dir(bare), "init", "-q", "--bare", bare)
			return bare, safegit.Repo{Root: bare, Dir: bare, Common: bare}, bare
		}},
		{"a link to a main checkout", func(t *testing.T) (string, safegit.Repo, string) {
			main := newRepo(t)
			link := tempDir(t) + "/link"
			if err := os.Symlink(main, link); err != nil {
				t.Fatal(err)
			}
			return link, safegit.Repo{Root: main, Dir: main + "/.git", Common: main + "/.git"}, main
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			folder, want, mainRoot := c.setup(t)

			got, err := safegit.Find(folder)

			if err != nil {
				t.Fatal(err)
			}
			if got != want || got.MainRoot() != mainRoot {
				t.Fatalf("Find = %+v with main root %s, want %+v with %s", got, got.MainRoot(), want, mainRoot)
			}
		})
	}
}

func TestFindRefusesAPlainFolder(t *testing.T) {
	_, err := safegit.Find(tempDir(t))

	if !errors.Is(err, safegit.ErrNoRepo) {
		t.Fatalf("err = %v, want ErrNoRepo", err)
	}
}

func TestWorktreeAcceptsOnlyAWorktreeOfTheRepo(t *testing.T) {
	cases := []struct {
		name string
		// setup returns the worktree to check. It gets the main checkout and its shared git folder.
		setup func(t *testing.T, main, common string) string
		// want is the name of the accepted folder in <common>/worktrees, or "" for a refusal.
		want string
	}{
		{"a worktree that git made", func(t *testing.T, main, _ string) string {
			return addWorktree(t, main, "wt")
		}, "wt"},
		{"a worktree whose name has a number", func(t *testing.T, main, _ string) string {
			addWorktree(t, main, "wt")
			return addWorktree(t, main, "wt")
		}, "wt1"},
		{"a worktree with relative links", func(t *testing.T, main, common string) string {
			wt := addWorktree(t, main, "wt")
			gitDir := common + "/worktrees/wt"
			toGitDir, _ := filepath.Rel(wt, gitDir)
			toGitFile, _ := filepath.Rel(gitDir, wt+"/.git")
			write(t, wt+"/.git", "gitdir: "+toGitDir+"\n")
			write(t, gitDir+"/gitdir", toGitFile+"\n")
			return wt
		}, "wt"},
		{"a link to a folder outside the worktrees folder", func(t *testing.T, main, _ string) string {
			wt := addWorktree(t, main, "wt")
			write(t, wt+"/.git", "gitdir: "+tempDir(t)+"\n")
			return wt
		}, ""},
		{"a link to another worktree's folder", func(t *testing.T, main, common string) string {
			wt := addWorktree(t, main, "wt")
			addWorktree(t, main, "other")
			write(t, wt+"/.git", "gitdir: "+common+"/worktrees/other\n")
			return wt
		}, ""},
		{"a link through a symbolic link", func(t *testing.T, main, common string) string {
			wt := addWorktree(t, main, "wt")
			if err := os.Symlink(common+"/worktrees/wt", common+"/worktrees/alias"); err != nil {
				t.Fatal(err)
			}
			write(t, wt+"/.git", "gitdir: "+common+"/worktrees/alias\n")
			return wt
		}, ""},
		{"a link to a nested folder", func(t *testing.T, main, common string) string {
			wt := addWorktree(t, main, "wt")
			write(t, wt+"/.git", "gitdir: "+common+"/worktrees/wt/refs\n")
			return wt
		}, ""},
		{"a worktree with no back link", func(t *testing.T, main, common string) string {
			wt := addWorktree(t, main, "wt")
			if err := os.Remove(common + "/worktrees/wt/gitdir"); err != nil {
				t.Fatal(err)
			}
			return wt
		}, ""},
		{"a .git file over the size limit", func(t *testing.T, main, common string) string {
			wt := addWorktree(t, main, "wt")
			write(t, wt+"/.git", "gitdir: "+common+"/worktrees"+strings.Repeat("/.", 3000)+"/wt\n")
			return wt
		}, ""},
		{"a .git folder", func(t *testing.T, _, _ string) string {
			dir := tempDir(t)
			if err := os.Mkdir(dir+"/.git", 0o700); err != nil {
				t.Fatal(err)
			}
			return dir
		}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			main := newRepo(t)
			repo, err := safegit.Find(main)
			if err != nil {
				t.Fatal(err)
			}
			dir := c.setup(t, main, repo.Common)

			got, err := repo.Worktree(dir)

			if c.want == "" {
				if gitErr := (*safegit.GitFileError)(nil); !errors.As(err, &gitErr) || got != "" {
					t.Fatalf("Worktree = %q, %v, want a GitFileError", got, err)
				}
				return
			}
			if want := repo.Common + "/worktrees/" + c.want; err != nil || got != want {
				t.Fatalf("Worktree = %q, %v, want %q", got, err, want)
			}
		})
	}
}
