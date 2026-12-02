package safegit_test

// A plain Push moves the remote branch only forward. The lease forms are tested through workspace.Push.

import (
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/safegit"
)

func TestAPlainPushMovesTheRemoteBranchOnlyForward(t *testing.T) {
	tests := []struct {
		name string
		// rewrite pushes a commit that does not descend from the remote's branch.
		rewrite bool
		ok      bool
	}{
		{"fast-forward", false, true},
		{"rewritten history", true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := tempDir(t)
			t.Setenv("HOME", tempDir(t))
			t.Setenv("XDG_CONFIG_HOME", tempDir(t))
			main, next := mergeRepo(t)
			remote := tempDir(t)
			git(t, remote, "init", "-q", "--bare")
			git(t, main, "push", "-q", remote, "main")
			start := revParse(t, main, "refs/heads/main")
			if tt.rewrite {
				git(t, main, "commit", "-q", "--amend", "--allow-empty", "-m", "rewritten")
				next = revParse(t, main, "refs/heads/main")
			}

			err := safegit.New(home).Push(find(t, main), safegit.Push{URL: remote, SHA: next, Branch: "main", Plain: true})

			want := start
			if tt.ok {
				want = next
			}
			if (err == nil) != tt.ok || revParse(t, remote, "refs/heads/main") != want {
				t.Errorf("Push = %v, remote main = %s, want ok %v and %s", err, revParse(t, remote, "refs/heads/main"), tt.ok, want)
			}
			assertEmptyFolder(t, home)
		})
	}
}
