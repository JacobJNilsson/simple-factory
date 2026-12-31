package codex_test

// A Codex session gets its limits from the -c flags alone, so the tests read the config that those flags hold.

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/provider"
	"github.com/JacobJNilsson/simple-factory/internal/provider/codex"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

// machine builds a home folder with three factories, and the variables that name other hidden places.
// The session under test belongs to the factory web.
func machine(t *testing.T) (base string, adapter provider.Provider) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks: %s", err)
	}
	for _, dir := range []string{"home/.sfy/factories/web", "home/.sfy/factories/other"} {
		if err := os.MkdirAll(filepath.Join(base, dir), 0o700); err != nil {
			t.Fatalf("MkdirAll: %s", err)
		}
	}
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("CODEX_HOME", "")
	t.Setenv("TMUX_TMPDIR", filepath.Join(base, "tmux"))
	t.Setenv("SSH_AUTH_SOCK", filepath.Join(base, "agent", "sock"))
	cfg := config.Config{AllowWrite: []string{filepath.Join(base, "cache")}, DenyRead: []string{"~/.ssh"}}
	return base, codex.New(cfg, filepath.Join(base, "home/.sfy/factories/web"))
}

// repoTask returns the session of a repo task whose clone lies in the factory folder, as the engine fills it for kind.
func repoTask(base, kind string) provider.Session {
	web := filepath.Join(base, "home/.sfy/factories/web")
	spec := session.Spec{
		Name: kind + "-t1", Kind: kind, Task: "t1", Model: "gpt", Prompt: "Do the task.",
		Dir: filepath.Join(web, "work/t1"), TrustDir: filepath.Join(web, "repos/app"),
		TaskFile: filepath.Join(web, "tasks/t1/task.md"), SharedDir: filepath.Join(web, "tasks/t1/shared"),
	}
	if kind == "worker" {
		common := filepath.Join(web, "repos/app/.git")
		spec.GitWrite = []string{
			filepath.Join(common, "worktrees/t1"), filepath.Join(common, "objects"),
			filepath.Join(common, "refs"), filepath.Join(common, "logs"),
		}
		spec.Protected = []string{"secrets/"}
	}
	return provider.Session{Spec: spec, Role: "The \"role\".\nLine two.", TempDir: filepath.Join(base, "home/.sfy/tmp/abc")}
}

type codexConfig struct {
	ApprovalPolicy        string `toml:"approval_policy"`
	DefaultPermissions    string `toml:"default_permissions"`
	DeveloperInstructions string `toml:"developer_instructions"`
	Permissions           map[string]struct {
		Filesystem map[string]string
		Network    map[string]bool
	}
	Projects map[string]map[string]string
	Hooks    struct {
		PermissionRequest []struct {
			Hooks []struct {
				Command string
				Timeout int
			}
		}
		State map[string]map[string]string
	}
}

// written returns the config of the -c flags of argv.
func written(t *testing.T, argv []string) codexConfig {
	t.Helper()
	var doc strings.Builder
	for i, word := range argv {
		if word == "-c" {
			doc.WriteString(argv[i+1] + "\n")
		}
	}
	var c codexConfig
	if _, err := toml.Decode(doc.String(), &c); err != nil {
		t.Fatalf("Decode %s: %s", doc.String(), err)
	}
	return c
}

func TestAWorkerGetsItsWholeConfigInTheCommand(t *testing.T) {
	base, adapter := machine(t)
	s := repoTask(base, "worker")

	cmd, err := adapter.Command(s)
	if err != nil {
		t.Fatalf("Command: %s", err)
	}
	got := written(t, cmd.Argv)

	in := func(p string) string { return filepath.Join(base, p) }
	web := "home/.sfy/factories/web/"
	git := web + "repos/app/.git/"
	wantFilesystem := map[string]string{
		":root": "read", in("cache"): "write", in(web + "work/t1"): "write", in("home/.sfy/tmp/abc"): "write",
		in(git + "worktrees/t1"): "write", in(git + "objects"): "write", in(git + "refs"): "write", in(git + "logs"): "write",
		in(web + "work/t1/secrets"): "read", in(git + "worktrees/t1/commondir"): "read",
		in(git + "worktrees/t1/gitdir"): "read", in(git + "worktrees/t1/config.worktree"): "read",
		in("home/.sfy/tmp"): "deny", in("home/.sfy/sessions"): "deny", in("home/.sfy/private"): "deny",
		in("home/.sfy/archived-factories"): "deny", in("home/.sfy/sfy.sock"): "deny",
		in(web + "sessions"): "deny", in(web + "private"): "deny", in(web + "sfy.sock"): "deny",
		in("home/.sfy/factories/other"): "deny", in("home/.sfy/factories/other/sessions"): "deny",
		in("home/.sfy/factories/other/private"): "deny",
		"/tmp":                                  "deny", "/run/user": "deny", "/run/docker": "deny", "/run/docker.sock": "deny",
		"/run/containerd": "deny", "/run/podman": "deny", "/run/dbus": "deny",
		in("home/.docker/run"): "deny", in("home/.docker/desktop"): "deny", in("tmux"): "deny",
		in("agent"): "deny", in("home/.codex/auth.json"): "deny", in("home/.ssh"): "deny",
	}
	// Keys that only one side holds, or that differ, fail the comparison.
	if filesystem := got.Permissions["sfy"].Filesystem; !maps.Equal(wantFilesystem, filesystem) {
		t.Errorf("filesystem %v,\nwant %v", filesystem, wantFilesystem)
	}
	untrusted := map[string]string{"trust_level": "untrusted"}
	wantProjects := map[string]map[string]string{in(web + "work/t1"): untrusted, in(web + "repos/app"): untrusted}
	if !reflect.DeepEqual(wantProjects, got.Projects) {
		t.Errorf("projects %v, want %v", got.Projects, wantProjects)
	}
	words := []string{got.ApprovalPolicy, got.DefaultPermissions, got.DeveloperInstructions}
	if !slices.Equal(words, []string{"never", "sfy", "The \"role\".\nLine two."}) || !got.Permissions["sfy"].Network["enabled"] {
		t.Errorf("settings %q, network %v", words, got.Permissions["sfy"].Network)
	}
	argv := cmd.Argv
	cmd.Argv = nil
	wantCommand := provider.Command{
		Keep: []string{"CODEX_HOME"}, Env: []string{"TMPDIR=" + s.TempDir},
		Drop: []string{"SSH_AUTH_SOCK"}, ReportSocket: true,
	}
	if !reflect.DeepEqual(wantCommand, cmd) {
		t.Errorf("command %+v, want %+v", cmd, wantCommand)
	}
	ends := slices.Concat(argv[:3], argv[len(argv)-2:])
	if !slices.Equal(ends, []string{"codex", "-m", "gpt", "--", "Do the task."}) {
		t.Errorf("first and last words %q", ends)
	}
}

func TestASessionReadsItsTaskAndRepoAndWritesNeither(t *testing.T) {
	for _, kind := range []string{"worker", "reviewer"} {
		t.Run(kind, func(t *testing.T) {
			base, adapter := machine(t)
			s := repoTask(base, kind)

			cmd, err := adapter.Command(s)
			if err != nil {
				t.Fatalf("Command: %s", err)
			}
			filesystem := written(t, cmd.Argv).Permissions["sfy"].Filesystem

			common := filepath.Join(s.Spec.TrustDir, ".git")
			for _, path := range []string{s.Spec.TaskFile, s.Spec.SharedDir, common, filepath.Join(common, "config"), filepath.Join(common, "hooks")} {
				// The most specific entry wins. The fixture lies below /tmp, so the walk stops at the fixture's base.
				access := "read"
				for p := path; p != base; p = filepath.Dir(p) {
					if a, ok := filesystem[p]; ok {
						access = a
						break
					}
				}
				if access != "read" {
					t.Errorf("access of %s is %q, want read", path, access)
				}
			}
		})
	}
}
