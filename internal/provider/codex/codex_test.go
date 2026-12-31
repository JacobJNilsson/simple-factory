package codex_test

// A Codex session gets its limits from the -c flags alone, so the tests read the config that those flags hold.

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/hostsocket"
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
	// The tasks folder belongs to the default factory, whose folder is .sfy.
	for _, dir := range []string{"home/.sfy/factories/web", "home/.sfy/factories/other", "home/.sfy/tasks"} {
		if err := os.MkdirAll(filepath.Join(base, dir), 0o700); err != nil {
			t.Fatalf("MkdirAll: %s", err)
		}
	}
	t.Setenv("HOME", filepath.Join(base, "home"))
	// The variables are those of the sfy process after a shell that sets CODEX_HOME and TMUX_TMPDIR.
	t.Setenv("CODEX_HOME", "")
	t.Setenv("SFY_CODEX_HOME", filepath.Join(base, "codex"))
	t.Setenv("TMUX_TMPDIR", "")
	t.Setenv("SFY_TMUX_TMPDIR", filepath.Join(base, "tmux"))
	t.Setenv("SSH_AUTH_SOCK", filepath.Join(base, "agent", "sock"))
	// A runtime folder and a tmux socket in places of their own, which no folder that the adapter names holds.
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(base, "runtime"))
	t.Setenv("TMUX", filepath.Join(base, "named")+",1,0")
	cfg := config.Config{AllowWrite: []string{filepath.Join(base, "cache")}, DenyRead: []string{"~/.ssh"}}
	return base, codex.New(cfg, filepath.Join(base, "home/.sfy/factories/web"), "/opt/sfy")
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
		SessionStart, UserPromptSubmit, PreToolUse, Stop, PermissionRequest hookGroups
		State                                                               map[string]map[string]string
	}
}

type hookGroups []struct {
	Hooks []struct{ Command string }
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
		// The .git file of the workspace names the git folder that git reads the config and hooks of.
		in(web + "work/t1/.git"): "read",
		in("home/.sfy/tmp"):      "deny", in("home/.sfy/sessions"): "deny", in("home/.sfy/private"): "deny",
		in("home/.sfy/archived-factories"): "deny", in("home/.sfy/sfy.sock"): "deny",
		in(web + "sessions"): "deny", in(web + "private"): "deny", in(web + "sfy.sock"): "deny",
		in("home/.sfy/factories/other"): "deny", in("home/.sfy/factories/other/sessions"): "deny",
		in("home/.sfy/factories/other/private"): "deny", in("home/.sfy/tasks"): "deny",
		"/tmp": "deny", "/run/user": "deny", "/run/docker": "deny", "/run/docker.sock": "deny",
		"/run/containerd": "deny", "/run/podman": "deny", "/run/dbus": "deny",
		in("home/.docker/run"): "deny", in("home/.docker/desktop"): "deny", in("tmux"): "deny",
		in("agent"): "deny", in("codex/auth.json"): "deny", in("home/.ssh"): "deny",
		in("runtime"): "deny", in("named"): "deny", in("agent/sock"): "deny", in("home/.sfy/factories/other/sfy.sock"): "deny",
	}
	// These places are outside the fixture, and a symbolic link of the machine may give one another name.
	uid := strconv.Itoa(os.Getuid())
	for _, p := range []string{
		"/run/user/" + uid, "/tmp/tmux-" + uid, in("tmux/tmux-" + uid), "/var/run/docker.sock", "/run/docker.sock",
		"/run/podman/podman.sock", "/run/containerd/containerd.sock", "/run/containerd/containerd.sock.ttrpc",
	} {
		wantFilesystem[config.CanonicalPath(p)] = "deny"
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
		Env:  []string{"TMPDIR=" + s.TempDir, "CODEX_HOME=" + in("codex")},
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
				access := accessOf(filesystem, base, path)
				if access != "read" {
					t.Errorf("access of %s is %q, want read", path, access)
				}
			}
		})
	}
}

// Codex looks up its work folder by the exact path, and Linux reports that path with all symbolic links resolved.
func TestAFolderReachedThroughALinkIsUntrustedUnderBothPaths(t *testing.T) {
	base, adapter := machine(t)
	target, link := filepath.Join(base, "home/.sfy/factories"), filepath.Join(base, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("Symlink: %s", err)
	}
	s := repoTask(base, "reviewer")
	s.Spec.Dir, s.Spec.TrustDir = link+"/web", link+"/other"

	cmd, err := adapter.Command(s)
	if err != nil {
		t.Fatalf("Command: %s", err)
	}
	got := slices.Sorted(maps.Keys(written(t, cmd.Argv).Projects))

	want := []string{target + "/other", target + "/web", link + "/other", link + "/web"}
	if !slices.Equal(want, got) {
		t.Errorf("projects %q, want %q", got, want)
	}
}

// The default factory's folder holds the other factories, the temporary folders and the session's own workspace.
func TestASessionOfTheDefaultFactoryKeepsItsFoldersAndNoOtherFactory(t *testing.T) {
	base, _ := machine(t)
	home := filepath.Join(base, "home/.sfy")
	s := repoTask(base, "worker")
	s.Spec.Dir, s.Spec.TrustDir = filepath.Join(home, "work/t1"), filepath.Join(home, "repos/app")
	s.Spec.GitWrite = nil

	cmd, err := codex.New(config.Config{}, home, "/opt/sfy").Command(s)
	if err != nil {
		t.Fatalf("Command: %s", err)
	}
	filesystem := written(t, cmd.Argv).Permissions["sfy"].Filesystem

	got := map[string]string{}
	for _, p := range []string{"work/t1", "work/t1/.git", "tmp/abc", "tmp/other", "sessions", "private", "sfy.sock", "factories/other", "factories/web"} {
		got[p] = accessOf(filesystem, base, filepath.Join(home, p))
	}
	want := map[string]string{
		"work/t1": "write", "work/t1/.git": "read", "tmp/abc": "write", "tmp/other": "deny", "sessions": "deny",
		"private": "deny", "sfy.sock": "deny", "factories/other": "deny", "factories/web": "deny",
	}
	if !maps.Equal(want, got) {
		t.Errorf("access %v, want %v", got, want)
	}
}

// accessOf returns the access that filesystem gives to path, where the most specific entry wins.
// The fixture lies below /tmp, which every session is denied, so the search stops at the fixture's base.
func accessOf(filesystem map[string]string, base, path string) string {
	for p := path; p != base && p != "/"; p = filepath.Dir(p) {
		if access, ok := filesystem[p]; ok {
			return access
		}
	}
	return filesystem[":root"]
}

func TestASessionHidesEveryPlaceOfTheHostsSocketsAndKeepsItsOwn(t *testing.T) {
	base, adapter := machine(t)
	s := repoTask(base, "worker")
	runtimes, sockets, err := hostsocket.Paths(filepath.Join(base, "home"))
	if err != nil {
		t.Fatalf("Paths: %s", err)
	}

	cmd, err := adapter.Command(s)
	if err != nil {
		t.Fatalf("Command: %s", err)
	}
	filesystem := written(t, cmd.Argv).Permissions["sfy"].Filesystem

	for _, p := range slices.Concat(runtimes, sockets) {
		access := accessOf(filesystem, base, config.CanonicalPath(p))
		if access != "deny" {
			t.Errorf("access of %s is %q, want deny", p, access)
		}
	}
	for _, p := range []string{s.Spec.Dir, s.TempDir, filepath.Join(s.TempDir, "sfy.sock")} {
		access := accessOf(filesystem, base, p)
		if access != "write" {
			t.Errorf("access of %s is %q, want write", p, access)
		}
	}
}
