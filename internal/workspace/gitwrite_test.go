package workspace_test

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/safegit"
	"github.com/JacobJNilsson/simple-factory/internal/task"
	"github.com/JacobJNilsson/simple-factory/internal/workspace"
)

// The exact list matters, because git runs the programs that the hooks folder and the config file of <common> name.
func TestGitWritePathsReturnsTheFourFoldersThatACommitWrites(t *testing.T) {
	gitEnv(t)
	repo := newRepo(t)
	ws := workspace.New(t.TempDir())
	tk := task.Task{ID: "t1", Repo: repo}
	dir, err := create(ws, tk)
	if err != nil {
		t.Fatal(err)
	}
	tk.Dir = dir

	got, err := ws.GitWritePaths(tk)

	if err != nil {
		t.Fatal(err)
	}
	gitDir := git(t, dir, "rev-parse", "--absolute-git-dir")
	common := filepath.Dir(filepath.Dir(gitDir))
	want := []string{gitDir, filepath.Join(common, "objects"), filepath.Join(common, "refs"), filepath.Join(common, "logs")}
	if !slices.Equal(got, want) {
		t.Errorf("GitWritePaths() = %q, want %q", got, want)
	}
}

func TestGitWritePathsReturnsNoPathForABrokenGitFile(t *testing.T) {
	gitEnv(t)
	repo := newRepo(t)
	ws := workspace.New(t.TempDir())
	tk := task.Task{ID: "t1", Repo: repo}
	dir, err := create(ws, tk)
	if err != nil {
		t.Fatal(err)
	}
	tk.Dir = dir
	writeTestFile(t, filepath.Join(dir, ".git"), "gitdir: "+filepath.Join(newRepo(t), ".git")+"\n")

	got, err := ws.GitWritePaths(tk)

	if gitErr := (*safegit.GitFileError)(nil); !errors.As(err, &gitErr) || got != nil {
		t.Errorf("GitWritePaths() = %q, %v, want no paths and a *GitFileError", got, err)
	}
}
