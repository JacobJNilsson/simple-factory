package safegit_test

// RemoteSHA asks a remote for the sha of one branch from a scratch repo, which it removes again.

import (
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/safegit"
)

func TestRemoteSHAReturnsTheShaOfTheBranchOrNothing(t *testing.T) {
	tests := []struct {
		name, format, branch string
		// found is true when the remote has the branch, so RemoteSHA must return its sha.
		found bool
	}{
		{"branch of a sha1 remote", "sha1", "main", true},
		{"branch of a sha256 remote", "sha256", "main", true},
		{"missing branch", "sha1", "feat/missing", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HOME", tempDir(t))
			t.Setenv("XDG_CONFIG_HOME", tempDir(t))
			home, remote := tempDir(t), tempDir(t)
			git(t, remote, "init", "-q", "-b", "main", "--object-format="+tt.format)
			git(t, remote, "commit", "-q", "--allow-empty", "-m", "start")
			want := ""
			if tt.found {
				want = revParse(t, remote, "refs/heads/main")
			}

			got, err := safegit.New(home).RemoteSHA(remote, tt.branch)

			if err != nil || got != want {
				t.Errorf("RemoteSHA = %q, %v, want %q", got, err, want)
			}
			assertEmptyFolder(t, home)
		})
	}
}

func TestRemoteSHAFailsForARemoteThatDoesNotAnswer(t *testing.T) {
	r := runner(t)

	_, err := r.RemoteSHA(tempDir(t)+"/missing", "main")

	if err == nil {
		t.Error("RemoteSHA found a branch on a missing remote")
	}
}
