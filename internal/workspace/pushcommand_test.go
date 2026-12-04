package workspace_test

// The worker's push command, run by hand in the workspace, moves only the task branch to the recorded push URL.
// No program of the repo's config runs, and the repo's http and credential keys for the URL lose to the command's own values.

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/safegit"
	"github.com/JacobJNilsson/simple-factory/internal/workspace"
)

// sh runs script with sh -c in dir with no terminal prompt, and returns its output and error.
func sh(t *testing.T, dir, script string) (string, error) {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "sh", "-c", script)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// markerScript writes an executable script that creates a marker file, and returns the script's path and the marker's path.
func markerScript(t *testing.T) (script, marker string) {
	t.Helper()
	dir := t.TempDir()
	script, marker = filepath.Join(dir, "run"), filepath.Join(dir, "marker")
	writeHook(t, script, "#!/bin/sh\ntouch "+marker+"\ncat >/dev/null\n")
	return script, marker
}

func TestTheWorkerPushCommandPushesTheBranch(t *testing.T) {
	ws, tk, dir := pushTask(t)
	git(t, dir, "tag", "sfy/t1", "HEAD~1")
	tip := git(t, dir, "rev-parse", "HEAD")

	cmd, err := ws.PushCommand(tk)
	if err != nil {
		t.Fatal(err)
	}
	out, err := sh(t, dir, cmd)
	if err != nil {
		t.Fatalf("%s: %v\n%s", cmd, err, out)
	}

	if got, want := refs(t, tk.PushURL), "refs/heads/sfy/t1 "+tip; got != want {
		t.Errorf("remote refs = %q, want %q", got, want)
	}
}

func TestTheWorkerPushCommandRunsNothingFromTheRepoConfig(t *testing.T) {
	tests := []struct {
		name string
		// configure sets the repo's config so that git runs script during a push that honours the config.
		configure func(t *testing.T, repo, remote, script, marker string)
		// ok says that the push succeeds. A redirect to ext:: fails, because the command allows only the URL's own protocol.
		ok bool
	}{
		{"pre-push hook", func(t *testing.T, repo, _, script, _ string) {
			hooks := filepath.Join(repo, ".git", "hooks")
			if err := os.MkdirAll(hooks, 0o700); err != nil {
				t.Fatal(err)
			}
			writeHook(t, filepath.Join(hooks, "pre-push"), "#!/bin/sh\nexec "+script+"\n")
		}, true},
		{"core.hooksPath", func(t *testing.T, repo, _, script, _ string) {
			hooks := t.TempDir()
			for _, name := range []string{"pre-push", "reference-transaction", "post-update"} {
				writeHook(t, filepath.Join(hooks, name), "#!/bin/sh\nexec "+script+"\n")
			}
			git(t, repo, "config", "core.hooksPath", hooks)
		}, true},
		{"core.fsmonitor", func(t *testing.T, repo, _, script, _ string) {
			git(t, repo, "config", "core.fsmonitor", script)
		}, true},
		{"core.askPass", func(t *testing.T, repo, _, script, _ string) {
			git(t, repo, "config", "core.askPass", script)
		}, true},
		{"credential.helper", func(t *testing.T, repo, _, _, marker string) {
			git(t, repo, "config", "credential.helper", "!touch "+marker)
		}, true},
		{"push.gpgSign", func(t *testing.T, repo, remote, script, _ string) {
			git(t, remote, "config", "receive.certNonceSeed", "seed")
			git(t, repo, "config", "push.gpgSign", "true")
			git(t, repo, "config", "gpg.program", script)
		}, true},
		{"core.alternateRefsCommand", func(t *testing.T, repo, _, script, _ string) {
			git(t, repo, "config", "core.alternateRefsCommand", script)
		}, true},
		{"insteadOf to ext::", func(t *testing.T, repo, remote, _, marker string) {
			git(t, repo, "config", "protocol.ext.allow", "always")
			git(t, repo, "config", "url.ext::sh -c touch% "+marker+".insteadOf", remote)
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ws, tk, dir := pushTask(t)
			script, marker := markerScript(t)
			tt.configure(t, tk.Repo, tk.PushURL, script, marker)

			cmd, err := ws.PushCommand(tk)
			if err != nil {
				t.Fatal(err)
			}
			out, err := sh(t, dir, cmd)

			if (err == nil) != tt.ok {
				t.Errorf("push error = %v, want ok %v\n%s", err, tt.ok, out)
			}
			if _, err := os.Lstat(marker); err == nil {
				t.Error("a program of the repo's config ran")
			}
		})
	}
}

func TestTheWorkerPushCommandPushesNoTagWithFollowTags(t *testing.T) {
	ws, tk, dir := pushTask(t)
	git(t, tk.Repo, "config", "push.followTags", "true")
	git(t, dir, "tag", "-a", "-m", "v1", "v1")
	tip := git(t, dir, "rev-parse", "HEAD")

	cmd, err := ws.PushCommand(tk)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := sh(t, dir, cmd); err != nil {
		t.Fatalf("%s: %v\n%s", cmd, err, out)
	}

	if got, want := refs(t, tk.PushURL), "refs/heads/sfy/t1 "+tip; got != want {
		t.Errorf("remote refs = %q, want %q", got, want)
	}
}

func TestTheWorkerPushCommandOverridesHttpKeys(t *testing.T) {
	ws, tk, dir := pushTask(t)
	tk.PushURL = "https://example.com/r.git"
	git(t, tk.Repo, "config", "http."+tk.PushURL+".proxy", "http://other:3128")
	git(t, tk.Repo, "config", "http."+tk.PushURL+".curloptResolve", "example.com:443:192.0.2.1")
	git(t, tk.Repo, "config", "http."+tk.PushURL+".extraHeader", "X-Other: 1")
	git(t, tk.Repo, "config", "http."+tk.PushURL+".saveCookies", "true")
	cmd, err := ws.PushCommand(tk)
	if err != nil {
		t.Fatal(err)
	}
	options, _, _ := strings.Cut(cmd, " push --no-verify ")

	tests := []struct{ key, want string }{
		{"http.proxy", ""},
		{"http.curloptResolve", ""},
		{"http.extraHeader", ""},
		{"http.saveCookies", "false"},
	}
	for _, tt := range tests {
		got, err := sh(t, dir, options+" config --get-urlmatch "+tt.key+" "+tk.PushURL)

		if err != nil || got != tt.want {
			t.Errorf("%s = %q, %v, want %q", tt.key, got, err, tt.want)
		}
	}
}

func TestTheWorkerPushCommandRunsNoCredentialHelperOfTheURL(t *testing.T) {
	ws, tk, dir := pushTask(t)
	tk.PushURL = "https://example.com/r.git"
	_, marker := markerScript(t)
	git(t, tk.Repo, "config", "credential."+tk.PushURL+".helper", "!touch "+marker)
	cmd, err := ws.PushCommand(tk)
	if err != nil {
		t.Fatal(err)
	}
	options, _, _ := strings.Cut(cmd, " push --no-verify ")

	out, err := sh(t, dir, "printf 'url="+tk.PushURL+"\\n\\n' | "+options+" credential fill")

	if err == nil {
		t.Errorf("credential fill found a login: %s", out)
	}
	if _, err := os.Lstat(marker); err == nil {
		t.Error("the repo's credential helper for the URL ran")
	}
}

// The repo's insteadOf rule wins over the recorded URL, and sfy notices it only when it reads the remote after the push.
func TestAnInsteadOfRuleRedirectsTheWorkerPush(t *testing.T) {
	ws, tk, dir := pushTask(t)
	second := bareRemote(t)
	git(t, tk.Repo, "config", "url."+second+".insteadOf", tk.PushURL)

	cmd, err := ws.PushCommand(tk)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := sh(t, dir, cmd); err != nil {
		t.Fatalf("%s: %v\n%s", cmd, err, out)
	}

	if got := refs(t, tk.PushURL); got != "" {
		t.Errorf("the recorded remote holds %q, want no ref", got)
	}
	if got := refs(t, second); got == "" {
		t.Error("the second remote holds no ref")
	}
}

func TestTheWorkerPushCommandRefuses(t *testing.T) {
	tests := []struct {
		name string
		// pushURL is the task's recorded push URL, or "" for none.
		pushURL string
		// otherLink points the workspace's git link at a worktree of another repo.
		otherLink bool
		// want reports whether err is the expected error type.
		want func(err error) bool
	}{
		{"no URL", "", false, func(err error) bool { return errors.As(err, new(*workspace.NoPushURLError)) }},
		{"the git link of another repo", "https://example.com/r.git", true, func(err error) bool { return errors.As(err, new(*safegit.GitFileError)) }},
		{"a URL with a password", "https://user:secret@example.com/r.git", false, func(err error) bool { return errors.As(err, new(*workspace.PasswordURLError)) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ws, tk, dir := pushTask(t)
			tk.PushURL = tt.pushURL
			if tt.otherLink {
				other := newRepo(t)
				git(t, other, "worktree", "add", "-q", "--detach", filepath.Join(t.TempDir(), "wt"))
				writeTestFile(t, filepath.Join(dir, ".git"), "gitdir: "+filepath.Join(other, ".git", "worktrees", "wt")+"\n")
			}

			cmd, err := ws.PushCommand(tk)

			if !tt.want(err) || cmd != "" {
				t.Errorf("PushCommand = %q, %v", cmd, err)
			}
		})
	}
}
