package safegit

// A worker's push command names one refspec at the recorded URL, with -c options that override the repo's config.
// A word that a permission rule cannot hold gives a *RuleTextError and no command.

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestPushCommand(t *testing.T) {
	tests := []struct {
		name   string
		global string
		push   Push
		// want lists words that the command holds in this order, with other words allowed between them.
		want []string
		// absent is a prefix that no -c value of the command starts with, or "" for no check.
		absent string
		// ruleError says that the command fails with a *RuleTextError.
		ruleError bool
	}{
		{name: "an https URL with no lease", push: Push{URL: "https://example.com/r.git", Branch: "b", Plain: true},
			want: []string{"git",
				"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.askPass=",
				"-c", "protocol.allow=never", "-c", "protocol.ext.allow=never", "-c", "protocol.fd.allow=never",
				"-c", "protocol.file.allow=never", "-c", "protocol.https.allow=always",
				"-c", "push.gpgSign=false", "-c", "push.followTags=false", "-c", "push.recurseSubmodules=no", "-c", "push.pushOption=",
				"-c", "core.sshCommand=ssh", "-c", "credential.helper=",
				"-c", "http.https://example.com/r.git.proxy=", "-c", "http.https://example.com/r.git.curloptResolve=",
				"-c", "http.https://example.com/r.git.extraHeader=", "-c", "http.https://example.com/r.git.cookieFile=",
				"-c", "http.https://example.com/r.git.saveCookies=false", "-c", "http.https://example.com/r.git.sslVerify=true",
				"push", "--no-verify", "--", "https://example.com/r.git", "refs/heads/b:refs/heads/b"},
			absent: "--force-with-lease"},
		{name: "an ssh URL with a lease", push: Push{URL: "git@example.com:r.git", Branch: "b", Lease: "abc"},
			want:   []string{"protocol.ssh.allow=always", "push", "--no-verify", "--force-with-lease=refs/heads/b:abc", "--", "git@example.com:r.git"},
			absent: "http."},
		{name: "a new branch", push: Push{URL: "git@example.com:r.git", Branch: "b"},
			want: []string{"--force-with-lease=refs/heads/b:", "--"}},
		{name: "a local path", push: Push{URL: "/srv/r.git", Branch: "b", Plain: true},
			want: []string{"protocol.file.allow=always", "push"}},
		{name: "the operator's ssh command and helpers",
			global: "[core]\n\tsshCommand = ssh -4\n[credential]\n\thelper = cache\n\thelper = store\n",
			push:   Push{URL: "git@example.com:r.git", Branch: "b", Plain: true},
			want:   []string{"core.sshCommand=ssh -4", "credential.helper=", "credential.helper=cache", "credential.helper=store", "push"}},
		{name: "the operator's proxy and certificate check",
			global: "[http]\n\tproxy = http://proxy:3128\n[http \"https://example.com\"]\n\tsslVerify = false\n",
			push:   Push{URL: "https://example.com/r.git", Branch: "b", Plain: true},
			want:   []string{"http.https://example.com/r.git.proxy=http://proxy:3128", "http.https://example.com/r.git.sslVerify=false"}},
		{name: "a helper key with =", global: "[credential \"https://example.com/?a=b\"]\n\thelper = store\n",
			push: Push{URL: "git@example.com:r.git", Branch: "b", Plain: true}, ruleError: true},
		{name: "a branch with *", push: Push{URL: "git@example.com:r.git", Branch: "b*", Plain: true}, ruleError: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRunner(t.TempDir(), loginFiles(t, "", tt.global))

			got, err := r.PushCommand(tt.push)

			var ruleErr *RuleTextError
			if tt.ruleError {
				if !errors.As(err, &ruleErr) {
					t.Fatalf("PushCommand() error = %v, want a *RuleTextError", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !inOrder(got, tt.want) {
				t.Errorf("PushCommand() = %q, want the words %q in this order", got, tt.want)
			}
			if tt.absent != "" && slices.ContainsFunc(got, func(w string) bool { return strings.HasPrefix(w, tt.absent) }) {
				t.Errorf("PushCommand() = %q, want no word that starts with %q", got, tt.absent)
			}
		})
	}
}

// inOrder reports whether got holds every word of want in the order of want.
func inOrder(got, want []string) bool {
	for _, w := range got {
		if len(want) > 0 && w == want[0] {
			want = want[1:]
		}
	}
	return len(want) == 0
}
