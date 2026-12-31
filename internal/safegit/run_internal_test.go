package safegit

// A git call gets the operator's login settings from the system and global files only.
// No inherited git variable reaches it, apart from the identity and GIT_CONFIG_GLOBAL.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// loginFiles writes the given system and global config texts to a new folder and returns their paths.
// An empty text leaves its file missing.
func loginFiles(t *testing.T, system, global string) configFiles {
	t.Helper()
	dir := t.TempDir()
	files := configFiles{system: filepath.Join(dir, "system"), global: filepath.Join(dir, "global")}
	for path, text := range map[string]string{files.system: system, files.global: global} {
		if text == "" {
			continue
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return files
}

func TestEnvironmentKeepsOnlyIdentityAndLoginVariables(t *testing.T) {
	tests := []struct {
		name string
		// agent is the SFY_AGENT of the caller, or "" for the operator and the sfy process.
		agent      string
		keepGlobal bool
	}{
		{"no agent", "", true},
		{"the lead", "lead", true},
		{"a worker", "worker-t1", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inherited := []string{
				"GIT_CONFIG_PARAMETERS='a.b=c'", "GIT_CONFIG_COUNT=1", "GIT_CONFIG_GLOBAL=/x", "GIT_SSH_COMMAND=x", "GIT_DIR=/x",
				"SSH_ASKPASS=/x", "GIT_AUTHOR_NAME=A", "SSH_AUTH_SOCK=/agent", "SFY_AGENT=" + tt.agent,
			}

			env := environment(inherited, nil)

			for _, kv := range inherited {
				want := kv == "GIT_AUTHOR_NAME=A" || kv == "SSH_AUTH_SOCK=/agent" || strings.HasPrefix(kv, "SFY_") ||
					(kv == "GIT_CONFIG_GLOBAL=/x" && tt.keepGlobal)
				if got := slices.Contains(env, kv); got != want {
					t.Errorf("%s in the environment = %v, want %v", kv, got, want)
				}
			}
		})
	}
}

func TestReadLoginReturnsTheOperatorsLoginSettingsInOrder(t *testing.T) {
	tests := []struct {
		name, system, global string
		// included is the text of the file "included" beside the global file, or "" for none.
		included string
		want     []setting
	}{
		{"no files", "", "", "",
			[]setting{{"core.sshCommand", "ssh"}, {"credential.helper", ""}}},
		{"a global value", "", "[credential]\n\thelper = store\n", "",
			[]setting{{"core.sshCommand", "ssh"}, {"credential.helper", ""}, {"credential.helper", "store"}}},
		{"values in both files", "[core]\n\tsshCommand = ssh -4\n[credential]\n\thelper = cache\n", "[core]\n\tsshCommand = ssh -6\n[credential]\n\thelper = store\n", "",
			[]setting{{"core.sshCommand", "ssh -6"}, {"credential.helper", ""}, {"credential.helper", "cache"}, {"credential.helper", "store"}}},
		{"a helper for one URL", "", "[credential \"https://example.com\"]\n\thelper = store\n", "",
			[]setting{{"core.sshCommand", "ssh"}, {"credential.helper", ""}, {"credential.https://example.com.helper", "store"}}},
		{"a URL with =", "", "[credential \"https://example.com/?a=b\"]\n\thelper = store\n", "",
			[]setting{{"core.sshCommand", "ssh"}, {"credential.helper", ""}, {"credential.https://example.com/?a=b.helper", "store"}}},
		{"an empty value", "", "[credential]\n\thelper =\n\thelper = store\n", "",
			[]setting{{"core.sshCommand", "ssh"}, {"credential.helper", ""}, {"credential.helper", ""}, {"credential.helper", "store"}}},
		{"an http proxy, which is no login setting", "", "[http]\n\tproxy = http://proxy:3128\n\tsslVerify = false\n", "",
			[]setting{{"core.sshCommand", "ssh"}, {"credential.helper", ""}}},
		{"an included file", "", "[include]\n\tpath = included\n", "[credential]\n\thelper = store\n",
			[]setting{{"core.sshCommand", "ssh"}, {"credential.helper", ""}, {"credential.helper", "store"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := loginFiles(t, tt.system, tt.global)
			if tt.included != "" {
				if err := os.WriteFile(filepath.Join(filepath.Dir(files.global), "included"), []byte(tt.included), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			got, err := readLogin(t.TempDir(), files)

			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("readLogin() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestABrokenLoginFileFailsOnlyCallsThatReachARemote(t *testing.T) {
	remote := t.TempDir()
	r := newRunner(t.TempDir(), loginFiles(t, "", "[credential\n"))
	if _, err := r.run(remote, Offline, nil, "init", "--bare"); err != nil {
		t.Fatalf("offline call: %v", err)
	}

	_, err := r.run(t.TempDir(), LocalRemote, nil, "ls-remote", remote)

	if err == nil {
		t.Fatal("a call that reaches a remote ran with a broken login file")
	}
}

func TestAReposLoginSettingsComeBeforeTheOperators(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	r := newRunner(t.TempDir(), loginFiles(t, "", "[core]\n\tsshCommand = operator-ssh\n[credential]\n\thelper = operator-helper\n"))
	repo := t.TempDir()
	for _, args := range [][]string{
		{"init"},
		{"config", "core.sshCommand", "repo-ssh"},
		{"config", "credential.helper", "repo-helper"},
	} {
		if _, err := r.run(repo, Offline, nil, args...); err != nil {
			t.Fatal(err)
		}
	}

	ssh, err := r.run(repo, Offline, nil, "config", "--get", "core.sshCommand")
	if err != nil {
		t.Fatal(err)
	}
	helpers, err := r.run(repo, Offline, nil, "config", "--get-all", "credential.helper")
	if err != nil {
		t.Fatal(err)
	}

	// Git uses the last core.sshCommand, and an empty credential.helper drops the helpers before it.
	if ssh != "operator-ssh" {
		t.Errorf("core.sshCommand = %q, want operator-ssh", ssh)
	}
	if helpers != "repo-helper\n\noperator-helper" {
		t.Errorf("credential.helper values = %q, want repo-helper, an empty value, operator-helper", helpers)
	}
}
