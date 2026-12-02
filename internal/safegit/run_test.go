package safegit_test

// Only a call that the caller marks as LocalRemote may read a remote at a local path.

import (
	"errors"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/safegit"
)

func TestALocalRemoteNeedsLocalRemote(t *testing.T) {
	t.Setenv("HOME", tempDir(t))
	t.Setenv("XDG_CONFIG_HOME", tempDir(t))
	remote := tempDir(t)
	git(t, remote, "init", "--bare")
	r := safegit.New(tempDir(t))
	repo := find(t, newRepo(t))
	for _, url := range []string{remote, "file://" + remote} {
		t.Run(url, func(t *testing.T) {
			if _, err := r.Shared(repo, safegit.LocalRemote, "ls-remote", url); err != nil {
				t.Fatalf("LocalRemote: %v", err)
			}

			_, err := r.Shared(repo, safegit.Remote, "ls-remote", url)

			// The error names the failed subcommand, and neither of its text fields holds the URL.
			var gitErr *safegit.Error
			if !errors.As(err, &gitErr) || gitErr.Subcommand != "ls-remote" {
				t.Fatalf("Remote with a local path = %v, want a failed ls-remote", err)
			}
			if strings.Contains(gitErr.Subcommand, url) || strings.Contains(gitErr.Stderr, url) {
				t.Errorf("the error holds the URL: subcommand %q, stderr %q", gitErr.Subcommand, gitErr.Stderr)
			}
		})
	}
}
