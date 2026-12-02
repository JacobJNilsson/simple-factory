package workspace_test

// Push sends the task branch's sha to the recorded push URL and to no other place, with a lease on the recorded sha.
// The repo's config and hooks take no part, and the remote gets no ref other than the task branch.

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/safegit"
	"github.com/JacobJNilsson/simple-factory/internal/task"
	"github.com/JacobJNilsson/simple-factory/internal/workspace"
)

// pushTask returns a task whose branch sfy/t1 holds one commit more than the repo's default branch, and its worktree.
// The task's push URL is a new empty bare remote, which the tests read after the push.
func pushTask(t *testing.T) (ws *workspace.Workspaces, tk task.Task, dir string) {
	t.Helper()
	ws, tk, dir = newWorktree(t, "t1")
	commitFile(t, dir, "task.txt", "from the task")
	tk.PushURL = bareRemote(t)
	return ws, tk, dir
}

// bareRemote returns a new empty bare repo.
func bareRemote(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "--bare")
	return dir
}

// refs returns every ref of the repo at dir with its sha, one per line.
func refs(t *testing.T, dir string) string {
	t.Helper()
	return git(t, dir, "for-each-ref", "--format=%(refname) %(objectname)")
}

func TestPushMovesOnlyTheTaskBranchToItsSha(t *testing.T) {
	ws, tk, dir := pushTask(t)
	git(t, tk.Repo, "config", "push.followTags", "true")
	git(t, dir, "tag", "-a", "-m", "v1", "v1")
	tip := git(t, dir, "rev-parse", "HEAD")

	sha, err := ws.Push(tk)
	if err != nil {
		t.Fatal(err)
	}

	if sha != tip {
		t.Errorf("Push returned %s, want %s", sha, tip)
	}
	if got, want := refs(t, tk.PushURL), "refs/heads/sfy/t1 "+tip; got != want {
		t.Errorf("remote refs = %q, want %q", got, want)
	}
}

func TestPushUsesTheRecordedURLWhateverTheReposConfigSays(t *testing.T) {
	tests := []struct {
		name string
		// setting returns a config key and value of the repo that names the remote second in place of the recorded one.
		setting func(second, recorded string) (key, value string)
	}{
		{"origin", func(s, _ string) (string, string) { return "remote.origin.url", s }},
		{"push URL of origin", func(s, _ string) (string, string) { return "remote.origin.pushurl", s }},
		{"insteadOf", func(s, r string) (string, string) { return "url." + s + ".insteadOf", r }},
		{"pushInsteadOf", func(s, r string) (string, string) { return "url." + s + ".pushInsteadOf", r }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ws, tk, _ := pushTask(t)
			second := bareRemote(t)
			key, value := tt.setting(second, tk.PushURL)
			git(t, tk.Repo, "config", key, value)

			if _, err := ws.Push(tk); err != nil {
				t.Fatal(err)
			}

			if got := refs(t, second); got != "" {
				t.Errorf("the second remote holds %q, want no ref", got)
			}
			if got := refs(t, tk.PushURL); got == "" {
				t.Error("the recorded remote holds no ref")
			}
		})
	}
}

func TestPushRunsNoPrePushHook(t *testing.T) {
	tests := []struct {
		name string
		// hooksPath is the repo's core.hooksPath, or "" for git's default hooks folder in the shared git folder.
		hooksPath string
	}{
		{"default folder", ""},
		{"relative core.hooksPath", "hooks"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ws, tk, dir := pushTask(t)
			marker := filepath.Join(t.TempDir(), "marker")
			hooks := filepath.Join(tk.Repo, ".git", "hooks")
			if tt.hooksPath != "" {
				git(t, tk.Repo, "config", "core.hooksPath", tt.hooksPath)
				hooks = filepath.Join(dir, tt.hooksPath)
			}
			if err := os.MkdirAll(hooks, 0o700); err != nil {
				t.Fatal(err)
			}
			writeHook(t, filepath.Join(hooks, "pre-push"), "#!/bin/sh\ntouch "+marker+"\n")

			if _, err := ws.Push(tk); err != nil {
				t.Fatal(err)
			}

			if _, err := os.Lstat(marker); err == nil {
				t.Error("the repo's pre-push hook ran")
			}
		})
	}
}

// writeHook writes an executable file at path.
func writeHook(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestPushMovesTheRemoteBranchOnlyFromTheLease(t *testing.T) {
	tests := []struct {
		name string
		// onRemote pushes the task's first commit to the remote before the change.
		onRemote bool
		// change is what happens to the task branch after that: "", "commit" or "amend".
		change string
		// lease names the task's lease: "" for none, "first" for the task's first commit, "base" for the default branch.
		lease string
		ok    bool
		// remote names the sha that the remote branch must have at the end: "first" or "tip".
		remote string
	}{
		{"new branch", false, "", "", true, "tip"},
		{"existing branch with an empty lease", true, "commit", "", false, "first"},
		{"correct lease after a rebase", true, "amend", "first", true, "tip"},
		{"stale lease with a new commit", true, "commit", "base", false, "first"},
		{"repeat of the same sha", true, "", "base", true, "tip"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ws, tk, dir := pushTask(t)
			first := git(t, dir, "rev-parse", "HEAD")
			if tt.onRemote {
				git(t, dir, "push", "-q", tk.PushURL, "HEAD:refs/heads/sfy/t1")
			}
			switch tt.change {
			case "commit":
				commitFile(t, dir, "more.txt", "more")
			case "amend":
				git(t, dir, "commit", "-q", "--amend", "-m", "rebased")
			}
			shas := map[string]string{"": "", "first": first, "base": git(t, tk.Repo, "rev-parse", "HEAD"), "tip": git(t, dir, "rev-parse", "HEAD")}
			tk.Lease = shas[tt.lease]

			_, err := ws.Push(tk)

			if (err == nil) != tt.ok {
				t.Errorf("Push = %v, want ok %v", err, tt.ok)
			}
			if got, want := git(t, tk.PushURL, "rev-parse", "refs/heads/sfy/t1"), shas[tt.remote]; got != want {
				t.Errorf("remote branch at %s, want %s", got, want)
			}
		})
	}
}

func TestPushRefusesATaskWithoutARecord(t *testing.T) {
	ws, tk, _ := pushTask(t)
	tk.PushURL = ""

	_, err := ws.Push(tk)

	if !errors.As(err, new(*workspace.NoPushURLError)) {
		t.Errorf("Push = %v, want a *NoPushURLError", err)
	}
}

func TestPushRefusesAWorkspaceWithTheGitLinkOfAnotherRepo(t *testing.T) {
	ws, tk, dir := pushTask(t)
	other := newRepo(t)
	git(t, other, "worktree", "add", "-q", "--detach", filepath.Join(t.TempDir(), "wt"))
	writeTestFile(t, filepath.Join(dir, ".git"), "gitdir: "+filepath.Join(other, ".git", "worktrees", "wt")+"\n")

	_, err := ws.Push(tk)

	if !errors.As(err, new(*safegit.GitFileError)) {
		t.Errorf("Push = %v, want a *GitFileError", err)
	}
	if got := refs(t, tk.PushURL); got != "" {
		t.Errorf("remote refs = %q, want none", got)
	}
}
