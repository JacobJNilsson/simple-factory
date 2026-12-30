package claude_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/provider"
	"github.com/JacobJNilsson/simple-factory/internal/provider/claude"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

const bin = "/opt/sfy/sfy"

type hookEntry struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
	// AsyncRewake makes Claude Code wake the agent when the hook exits with code 2.
	AsyncRewake bool `json:"asyncRewake"`
}

type settings struct {
	Sandbox *struct {
		Enabled                  bool     `json:"enabled"`
		FailIfUnavailable        bool     `json:"failIfUnavailable"`
		AutoAllowBashIfSandboxed bool     `json:"autoAllowBashIfSandboxed"`
		AllowUnsandboxedCommands bool     `json:"allowUnsandboxedCommands"`
		ExcludedCommands         []string `json:"excludedCommands"`
		WeakerNetworkIsolation   bool     `json:"enableWeakerNetworkIsolation"`
		Network                  struct {
			AllowUnixSockets []string `json:"allowUnixSockets"`
		} `json:"network"`
		Filesystem struct {
			DenyRead   []string `json:"denyRead"`
			AllowRead  []string `json:"allowRead"`
			AllowWrite []string `json:"allowWrite"`
		} `json:"filesystem"`
	} `json:"sandbox"`
	Permissions struct {
		DefaultMode            string   `json:"defaultMode"`
		DenyInsteadOfPrompting *bool    `json:"denyInsteadOfPrompting"`
		Allow                  []string `json:"allow"`
		Deny                   []string `json:"deny"`
	} `json:"permissions"`
	Hooks map[string][]struct {
		Matcher string      `json:"matcher"`
		Hooks   []hookEntry `json:"hooks"`
	} `json:"hooks"`
}

func setup(t *testing.T, sfyBin string) (provider.Provider, string) {
	t.Helper()
	home := t.TempDir()
	return claude.New(config.Config{Allow: []string{"git", "make"}}, home, sfyBin, []string{home}), home
}

// setupSandbox gives the adapter sandbox lists and a fresh HOME that holds the allow_write folders.
func setupSandbox(t *testing.T) (provider.Provider, string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	home := t.TempDir()
	cfg := config.Config{
		Allow:      []string{"git status", "make"},
		DenyRead:   []string{"~/.ssh", "~/.aws"},
		AllowWrite: []string{"~/Library/Caches", "~/go/pkg/mod"},
	}
	return claude.New(cfg, home, bin, []string{home}), home
}

// command returns the argv of the adapter's command for spec.
func command(t *testing.T, p provider.Provider, spec session.Spec) []string {
	t.Helper()
	cmd, err := p.Command(claude.Session(p, spec))
	if err != nil {
		t.Fatal(err)
	}
	return cmd.Argv
}

func settingsPath(home, name string) string {
	return filepath.Join(home, "sessions", name, "settings.json")
}

func readSettings(t *testing.T, home, name string) settings {
	t.Helper()
	b, err := os.ReadFile(settingsPath(home, name))
	if err != nil {
		t.Fatal(err)
	}
	var s settings
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func worker() session.Spec {
	return session.Spec{
		Name: "worker-t1", Kind: "worker", Task: "t1", Dir: "/work/t1", Model: "sonnet",
		Prompt: "Do this task.", Protected: []string{"SPEC.md", "/abs/dir"}, Branch: "sfy/t1",
		TaskFile: "/state/tasks/t1/task.md", SharedDir: "/state/tasks/t1/shared",
	}
}

func leadSpec() session.Spec {
	return session.Spec{Name: "lead", Kind: "lead", Dir: "/state", Model: "opus", Prompt: "Start."}
}

func hookOf(t *testing.T, s settings, event string) hookEntry {
	t.Helper()
	groups := s.Hooks[event]
	if len(groups) != 1 || len(groups[0].Hooks) != 1 || groups[0].Hooks[0].Type != "command" {
		t.Fatalf("hook %s: %+v", event, groups)
	}
	return groups[0].Hooks[0]
}

func flagValue(t *testing.T, argv []string, flag string) string {
	t.Helper()
	i := slices.Index(argv, flag)
	if i < 0 || i+1 >= len(argv) {
		t.Fatalf("no %s in %v", flag, argv)
	}
	return argv[i+1]
}

func TestWorkerSettingsDenyQuestions(t *testing.T) {
	p, home := setup(t, bin)
	command(t, p, worker())

	s := readSettings(t, home, "worker-t1")

	if !slices.Contains(s.Permissions.Deny, "AskUserQuestion") {
		t.Errorf("deny lacks AskUserQuestion: %v", s.Permissions.Deny)
	}
}

func TestWorkerSettingsDenyEditsToEachProtectedPathAndItsFiles(t *testing.T) {
	p, home := setup(t, bin)
	command(t, p, worker())

	s := readSettings(t, home, "worker-t1")

	for _, want := range []string{"Edit(SPEC.md)", "Edit(SPEC.md/**)", "Edit(//abs/dir)", "Edit(//abs/dir/**)"} {
		if !slices.Contains(s.Permissions.Deny, want) {
			t.Errorf("deny lacks %s: %v", want, s.Permissions.Deny)
		}
	}
	if slices.Contains(s.Permissions.Deny, "Edit") {
		t.Errorf("a worker may edit: %v", s.Permissions.Deny)
	}
}

func TestProtectedPathLosesItsLeadingDotSlash(t *testing.T) {
	p, home := setup(t, bin)
	spec := worker()
	spec.Protected = []string{"./docs"}
	command(t, p, spec)

	s := readSettings(t, home, "worker-t1")

	for _, want := range []string{"Edit(docs)", "Edit(docs/**)"} {
		if !slices.Contains(s.Permissions.Deny, want) {
			t.Errorf("deny lacks %s: %v", want, s.Permissions.Deny)
		}
	}
}

func TestWorkerSettingsSetEveryHookToTheSfyBinary(t *testing.T) {
	p, home := setup(t, bin)
	command(t, p, worker())

	s := readSettings(t, home, "worker-t1")

	if got := hookOf(t, s, "Stop").Command; got != bin+" hook turn-ended" {
		t.Errorf("Stop runs %q", got)
	}
	if got := hookOf(t, s, "Notification").Command; got != bin+" hook idle" {
		t.Errorf("idle hook %q", got)
	}
	if got := hookOf(t, s, "PermissionRequest").Command; got != bin+" hook permission" {
		t.Errorf("PermissionRequest runs %q", got)
	}
}

func TestIdleHookMatchesOnlyIdlePrompts(t *testing.T) {
	p, home := setup(t, bin)
	command(t, p, worker())

	s := readSettings(t, home, "worker-t1")

	if got := s.Hooks["Notification"][0].Matcher; got != "idle_prompt" {
		t.Errorf("matcher %q", got)
	}
}

func TestOnlyPreToolUseHooksHaveALongTimeout(t *testing.T) {
	reviewer := worker()
	reviewer.Name, reviewer.Kind = "review-t1-1", "reviewer"
	for _, spec := range []session.Spec{leadSpec(), worker(), reviewer} {
		t.Run(spec.Kind, func(t *testing.T) {
			p, home := setup(t, bin)
			command(t, p, spec)

			s := readSettings(t, home, spec.Name)

			if len(s.Hooks["PreToolUse"]) == 0 {
				t.Fatal("no PreToolUse hook")
			}
			for event, groups := range s.Hooks {
				want := 10
				if event == "PreToolUse" {
					want = 60
				}
				for _, g := range groups {
					for _, h := range g.Hooks {
						if h.Timeout != want {
							t.Errorf("%s %q timeout = %d, want %d", event, h.Command, h.Timeout, want)
						}
					}
				}
			}
		})
	}
}

func TestHookQuotesABinaryPathWithASpace(t *testing.T) {
	p, home := setup(t, "/opt/my tools/sfy")
	command(t, p, worker())

	s := readSettings(t, home, "worker-t1")

	want := "'/opt/my tools/sfy' hook turn-ended"
	if got := hookOf(t, s, "Stop").Command; got != want {
		t.Errorf("Stop runs %q, want %q", got, want)
	}
}

func TestLeadSettingsAllowTheConfiguredCommandsAndSfy(t *testing.T) {
	p, home := setup(t, bin)
	command(t, p, leadSpec())

	s := readSettings(t, home, "lead")

	for _, want := range []string{"Bash(git *)", "Bash(make *)", "Bash(" + bin + " *)", "Bash(sfy *)"} {
		if !slices.Contains(s.Permissions.Allow, want) {
			t.Errorf("allow lacks %s: %v", want, s.Permissions.Allow)
		}
	}
}

func TestReviewerSettingsDenyEveryEdit(t *testing.T) {
	p, home := setup(t, bin)
	spec := worker()
	spec.Name, spec.Kind = "review-t1-1", "reviewer"
	command(t, p, spec)

	s := readSettings(t, home, "review-t1-1")

	for _, want := range []string{"AskUserQuestion", "Edit", "Write", "NotebookEdit"} {
		if !slices.Contains(s.Permissions.Deny, want) {
			t.Errorf("deny lacks %s: %v", want, s.Permissions.Deny)
		}
	}
}

func TestLeadSettingsDenyThePagesFolderOfEveryFactoryAlsoWithALayerThatAllowsMore(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	userHome := os.Getenv("HOME")
	other := filepath.Join(userHome, ".sfy", "factories", "other")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	cfg := config.Config{
		SessionRules: map[string]map[string]any{"lead": {"allow": []any{"Read(//**)"}}},
		SessionSettings: map[string]map[string]any{"lead": {"permissions": map[string]any{
			"defaultMode": "auto", "allow": []any{"Read"}, "deny": []any{},
		}}},
	}

	command(t, claude.New(cfg, home, bin, []string{home}), leadSpec())

	s := readSettings(t, home, "lead")
	var want []string
	for _, f := range []string{home, filepath.Join(userHome, ".sfy"), other} {
		want = append(want, "Read(/"+f+"/private/pages/**)", "Edit(/"+f+"/private/pages/**)")
	}
	if !slices.Equal(s.Permissions.Deny, want) {
		t.Errorf("lead deny rules = %v, want %v", s.Permissions.Deny, want)
	}
	if !slices.Contains(s.Permissions.Allow, "Read(//**)") || !slices.Contains(s.Permissions.Allow, "Read") || s.Permissions.DefaultMode != "auto" {
		t.Errorf("the layer did not allow more: %+v", s.Permissions)
	}
}

func TestLeadSettingsGuardMergesWithAHook(t *testing.T) {
	p, home := setup(t, bin)
	command(t, p, leadSpec())

	s := readSettings(t, home, "lead")

	groups := s.Hooks["PreToolUse"]
	if len(groups) != 2 || groups[0].Matcher != "" || len(groups[0].Hooks) != 1 || groups[0].Hooks[0].Command != bin+" hook working" ||
		groups[1].Matcher != "Bash" || len(groups[1].Hooks) != 1 || groups[1].Hooks[0].Command != bin+" hook merge-guard" {
		t.Errorf("PreToolUse hooks = %+v", groups)
	}
	post := s.Hooks["PostToolUse"]
	if len(post) != 1 || len(post[0].Hooks) != 1 || post[0].Hooks[0].Command != bin+" hook tool-done" || post[0].Hooks[0].Timeout != 10 {
		t.Errorf("PostToolUse hooks = %+v", post)
	}
	if hookOf(t, s, "Stop").Command == "" {
		t.Error("main has no Stop hook")
	}
}

func TestLeadSessionRulesAllowAddsMergeRules(t *testing.T) {
	home := t.TempDir()
	cfg := config.Config{SessionRules: map[string]map[string]any{"lead": {"allow": []any{"Bash(gh pr merge *)"}}}}
	p := claude.New(cfg, home, bin, []string{home})
	command(t, p, leadSpec())

	s := readSettings(t, home, "lead")

	if !slices.Contains(s.Permissions.Allow, "Bash(gh pr merge *)") {
		t.Errorf("allow lacks the extra rule: %v", s.Permissions.Allow)
	}
}

func TestWorkersAndReviewersGetOnlyTheWorkingHookAtToolCalls(t *testing.T) {
	cases := []struct {
		name        string
		kind        string
		unsandboxed bool
	}{
		{name: "worker-t1", kind: "worker"},
		{name: "worker-t2", kind: "worker", unsandboxed: true},
		{name: "review-t1-1", kind: "reviewer"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, home := setup(t, bin)
			spec := worker()
			spec.Name, spec.Kind, spec.Unsandboxed = c.name, c.kind, c.unsandboxed
			command(t, p, spec)

			hooks := readSettings(t, home, c.name).Hooks

			groups := hooks["PreToolUse"]
			if len(groups) != 1 || groups[0].Matcher != "" || len(groups[0].Hooks) != 1 || groups[0].Hooks[0].Command != bin+" hook working" {
				t.Errorf("PreToolUse hooks = %+v", groups)
			}
			if _, ok := hooks["PostToolUse"]; ok {
				t.Error("the session has the lead's tool-done hook")
			}
		})
	}
}

func TestArgvRunsClaude(t *testing.T) {
	p, _ := setup(t, bin)

	argv := command(t, p, worker())

	if argv[0] != "claude" {
		t.Errorf("command %q", argv[0])
	}
}

func TestCommandKeepsTheClaudeConfigDir(t *testing.T) {
	p, _ := setup(t, bin)

	cmd, err := p.Command(claude.Session(p, worker()))
	if err != nil {
		t.Fatalf("Command: %s", err)
	}

	want := []string{"CLAUDE_CONFIG_DIR"}
	if !slices.Equal(cmd.Keep, want) {
		t.Errorf("Keep %q, want %q", cmd.Keep, want)
	}
}

func TestArgvNamesTheSessionAndSetsTheModel(t *testing.T) {
	p, _ := setup(t, bin)

	argv := command(t, p, worker())

	if got := flagValue(t, argv, "--name"); got != "worker-t1" {
		t.Errorf("--name %q", got)
	}
	if got := flagValue(t, argv, "--model"); got != "sonnet" {
		t.Errorf("--model %q", got)
	}
	if slices.Contains(argv, "--system-prompt-snapshot") {
		t.Errorf("worker argv has --system-prompt-snapshot: %v", argv)
	}
}

func TestArgvAcceptsEditsAndPointsAtTheSettingsFile(t *testing.T) {
	p, home := setup(t, bin)

	argv := command(t, p, worker())

	if got := flagValue(t, argv, "--permission-mode"); got != "acceptEdits" {
		t.Errorf("--permission-mode %q", got)
	}
	if got := flagValue(t, argv, "--settings"); got != settingsPath(home, "worker-t1") {
		t.Errorf("--settings %q", got)
	}
}

func TestArgvPassesTheSessionsRoleToClaude(t *testing.T) {
	p, _ := setup(t, bin)
	s := claude.Session(p, worker())
	s.Role = "Count the parts."

	cmd, err := p.Command(s)
	if err != nil {
		t.Fatalf("Command: %s", err)
	}

	got := flagValue(t, cmd.Argv, "--append-system-prompt")
	if got != "Count the parts." {
		t.Errorf("system prompt %q, want the session's role", got)
	}
}

// pushReviewers lists the reviewer sessions whose settings must deny every git push.
func pushReviewers() map[string]session.Spec {
	editReviewer := reviewerSpec()
	editReviewer.Agent = "checker"
	unsandboxedReviewer := reviewerSpec()
	unsandboxedReviewer.Unsandboxed = true
	return map[string]session.Spec{
		"reviewer": reviewerSpec(), "reviewer with edit": editReviewer, "unsandboxed reviewer": unsandboxedReviewer,
	}
}

// TestAWorkerWithPushBranchRunsTheTwoPushCommandsOutsideTheSandbox checks the exact commands that a worker may run outside the sandbox at its push step.
func TestAWorkerWithPushBranchRunsTheTwoPushCommandsOutsideTheSandbox(t *testing.T) {
	p, home := setupSandbox(t)
	spec := worker()
	spec.PushBranch = "feat/x"
	command(t, p, spec)

	s := readSettings(t, home, spec.Name)

	wantExcluded := []string{"sfy report *", "sfy inbox", "git push origin feat/x", "git push --force-with-lease origin feat/x"}
	if got := s.Sandbox.ExcludedCommands; !slices.Equal(got, wantExcluded) {
		t.Errorf("excludedCommands = %v, want %v", got, wantExcluded)
	}
	for _, c := range wantExcluded[2:] {
		if !slices.Contains(s.Permissions.Allow, "Bash("+c+")") {
			t.Errorf("allow rules %v lack %s", s.Permissions.Allow, c)
		}
	}
	for _, r := range slices.Concat(s.Permissions.Allow, s.Sandbox.ExcludedCommands) {
		if strings.Contains(r, "git push *") {
			t.Errorf("entry %s allows any push", r)
		}
	}
}

// TestAWorkerGetsNoGitPushRule checks that a worker with no PushBranch has no git push rule, so its push stays in the sandbox until sfy asks for it.
func TestAWorkerGetsNoGitPushRule(t *testing.T) {
	unsandboxed := worker()
	unsandboxed.Unsandboxed = true
	custom := worker()
	custom.Name, custom.Agent = "loader-t1", "loader"
	readOnly := worker()
	readOnly.ReadOnly = true
	for name, spec := range map[string]session.Spec{"sandboxed worker": worker(), "unsandboxed worker": unsandboxed, "custom push agent": custom, "read-only worker": readOnly} {
		t.Run(name, func(t *testing.T) {
			p, home := setupSandbox(t)
			command(t, p, spec)

			perms := readSettings(t, home, spec.Name).Permissions

			for _, r := range slices.Concat(perms.Allow, perms.Deny) {
				if strings.Contains(r, "git ") && strings.Contains(r, " push") {
					t.Errorf("rule %s names git push", r)
				}
			}
		})
	}
}

func TestReviewersDenyEveryGitPush(t *testing.T) {
	for name, spec := range pushReviewers() {
		t.Run(name, func(t *testing.T) {
			p, home := setupSandbox(t)
			command(t, p, spec)

			perms := readSettings(t, home, spec.Name).Permissions

			for _, want := range []string{"Bash(git push*)", "Bash(git -* push*)"} {
				if !slices.Contains(perms.Deny, want) {
					t.Errorf("deny rules %q lack %s", perms.Deny, want)
				}
			}
			for _, r := range perms.Allow {
				if strings.Contains(r, "git push") {
					t.Errorf("allow rule %s", r)
				}
			}
		})
	}
}

func TestConfigPushRulesKeepTheReviewerDenyRules(t *testing.T) {
	for name, spec := range pushReviewers() {
		t.Run(name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			home := t.TempDir()
			extra := map[string]any{"allow": []any{"Bash(git push *)"}, "excluded_commands": []any{"git push *"}}
			cfg := config.Config{SessionRules: map[string]map[string]any{"reviewer": extra, "checker": extra}}
			command(t, claude.New(cfg, home, bin, []string{home}), spec)

			perms := readSettings(t, home, spec.Name).Permissions

			for _, want := range []string{"Bash(git push*)", "Bash(git -* push*)"} {
				if !slices.Contains(perms.Deny, want) {
					t.Errorf("deny rules %q lack %s", perms.Deny, want)
				}
			}
		})
	}
}

func TestArgvEndsWithThePrompt(t *testing.T) {
	p, _ := setup(t, bin)

	argv := command(t, p, worker())

	if got := argv[len(argv)-1]; got != "Do this task." {
		t.Errorf("last element %q", got)
	}
}

func TestSettingsFilePermissions(t *testing.T) {
	p, home := setup(t, bin)
	command(t, p, worker())

	dir, err := os.Stat(filepath.Join(home, "sessions", "worker-t1"))
	if err != nil || dir.Mode().Perm() != 0o700 {
		t.Errorf("folder %v, %v", dir, err)
	}
	f, err := os.Stat(settingsPath(home, "worker-t1"))
	if err != nil || f.Mode().Perm() != 0o600 {
		t.Errorf("file %v, %v", f, err)
	}
}

func TestCommandRejectsAnUnknownKind(t *testing.T) {
	p, _ := setup(t, bin)

	if _, err := p.Command(claude.Session(p, session.Spec{Name: "x", Kind: "boss"})); err == nil {
		t.Error("unknown kind accepted")
	}
}

func TestCommandRejectsAPathInTheName(t *testing.T) {
	p, _ := setup(t, bin)

	if _, err := p.Command(claude.Session(p, session.Spec{Name: "../x", Kind: "worker"})); err == nil {
		t.Error("path in name accepted")
	}
}

func TestLeadSettingsAllowRules(t *testing.T) {
	p, home := setup(t, bin)
	command(t, p, leadSpec())
	s := readSettings(t, home, "lead")

	for _, want := range []string{"Bash(sfy *)", "Read(/" + home + "/**)", "Bash(ls *)"} {
		t.Run(want, func(t *testing.T) {
			if !slices.Contains(s.Permissions.Allow, want) {
				t.Errorf("allow lacks %s: %v", want, s.Permissions.Allow)
			}
		})
	}
}

func TestLeadBashRulesAreTheConfigSfyAndLsRules(t *testing.T) {
	p, home := setup(t, bin)
	command(t, p, leadSpec())

	s := readSettings(t, home, "lead")

	var got []string
	for _, a := range s.Permissions.Allow {
		if strings.HasPrefix(a, "Bash") {
			got = append(got, a)
		}
	}
	want := []string{"Bash(git *)", "Bash(make *)", "Bash(" + bin + " *)", "Bash(sfy *)", "Bash(ls *)"}
	if !slices.Equal(got, want) {
		t.Errorf("Bash rules %v, want %v", got, want)
	}
}

func TestLeadHasNoPermissionModeFlag(t *testing.T) {
	p, _ := setup(t, bin)

	argv := command(t, p, leadSpec())

	if slices.Contains(argv, "--permission-mode") {
		t.Errorf("main argv has --permission-mode: %v", argv)
	}
}

func TestReviewerKeepsAcceptEditsFlag(t *testing.T) {
	p, _ := setup(t, bin)

	argv := command(t, p, reviewerSpec())

	if got := flagValue(t, argv, "--permission-mode"); got != "acceptEdits" {
		t.Errorf("--permission-mode %q", got)
	}
}

func TestWorkerAndReviewerMayReadOnlyTheirOwnTaskFileAndSharedFolder(t *testing.T) {
	for _, spec := range []session.Spec{worker(), reviewerSpec()} {
		p, home := setup(t, bin)
		command(t, p, spec)

		s := readSettings(t, home, spec.Name)

		var reads []string
		for _, a := range s.Permissions.Allow {
			if strings.HasPrefix(a, "Read(") {
				reads = append(reads, a)
			}
			if a == "Bash(ls *)" {
				t.Errorf("%s allows %s", spec.Name, a)
			}
		}
		want := []string{"Read(//state/tasks/t1/task.md)", "Read(//state/tasks/t1/shared/**)"}
		if !slices.Equal(reads, want) {
			t.Errorf("%s read rules = %v, want %v", spec.Name, reads, want)
		}
		for _, r := range reads {
			wide := strings.Contains(r, "*") && !strings.HasSuffix(r, "tasks/t1/shared/**)")
			if wide || strings.Contains(r, "tasks/t2/") || strings.Contains(r, "sessions") {
				t.Errorf("%s read rule %s is too wide", spec.Name, r)
			}
		}
	}
}

func TestAWorkerWithoutASharedFolderGetsNoSharedReadRule(t *testing.T) {
	spec := worker()
	spec.SharedDir = ""
	p, home := setup(t, bin)
	command(t, p, spec)

	allow := readSettings(t, home, spec.Name).Permissions.Allow

	for _, r := range allow {
		if r == "Read(/**)" || strings.Contains(r, "shared") {
			t.Errorf("allow rule %s for a spec with no shared folder", r)
		}
	}
}

func TestWorkerAndReviewerHideTheGitHubLoginByDefault(t *testing.T) {
	for _, spec := range []session.Spec{worker(), reviewerSpec()} {
		t.Setenv("HOME", t.TempDir())
		home := t.TempDir()
		cfg, err := config.Load(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		p := claude.New(cfg, home, bin, []string{home})
		command(t, p, spec)

		s := readSettings(t, home, spec.Name)

		if !slices.ContainsFunc(s.Sandbox.Filesystem.DenyRead, func(d string) bool { return strings.HasSuffix(d, "/.config/gh") }) {
			t.Errorf("%s DenyRead %v lacks ~/.config/gh", spec.Name, s.Sandbox.Filesystem.DenyRead)
		}
		for _, a := range s.Permissions.Allow {
			if strings.Contains(a, ".config/gh") {
				t.Errorf("%s allows %s", spec.Name, a)
			}
		}
	}
}

func TestWorkerAndReviewerKeepSecretsHiddenFromRead(t *testing.T) {
	for _, spec := range []session.Spec{worker(), reviewerSpec()} {
		p, home := setupSandbox(t)
		command(t, p, spec)

		s := readSettings(t, home, spec.Name)

		deny := s.Sandbox.Filesystem.DenyRead
		if len(deny) == 0 || deny[0] != filepath.Join(home, "sessions") {
			t.Errorf("%s DenyRead = %v, want it to start with the sessions folder", spec.Name, deny)
		}
		for _, secret := range []string{"/.ssh", "/.aws"} {
			if !slices.ContainsFunc(deny, func(d string) bool { return strings.HasSuffix(d, secret) }) {
				t.Errorf("%s DenyRead %v lacks %s", spec.Name, deny, secret)
			}
			for _, a := range s.Permissions.Allow {
				if strings.HasPrefix(a, "Read(") && strings.Contains(a, secret) {
					t.Errorf("%s allows %s", spec.Name, a)
				}
			}
		}
	}
}

func TestWorkerAndReviewerSandboxHidesEveryFactorysSessionsAndPrivateFoldersAndTheArchive(t *testing.T) {
	for _, spec := range []session.Spec{worker(), reviewerSpec()} {
		p, home := setupSandbox(t)
		userHome := os.Getenv("HOME")
		other := filepath.Join(userHome, ".sfy", "factories", "other")
		if err := os.MkdirAll(other, 0o700); err != nil {
			t.Fatal(err)
		}
		// An agent's own empty deny_read list replaces the factory's list and must not uncover these folders.
		spec.DenyRead = &[]string{}

		command(t, p, spec)

		deny := readSettings(t, home, spec.Name).Sandbox.Filesystem.DenyRead
		want := []string{
			filepath.Join(home, "sessions"), filepath.Join(home, "private"),
			filepath.Join(userHome, ".sfy", "sessions"), filepath.Join(userHome, ".sfy", "private"),
			filepath.Join(other, "sessions"), filepath.Join(other, "private"),
			filepath.Join(userHome, ".sfy", "archived-factories"), filepath.Join(userHome, ".sfy", "tmp"),
		}
		if !slices.Equal(deny, want) {
			t.Errorf("%s denyRead = %v, want %v", spec.Name, deny, want)
		}
	}
}

func TestWorkerAndReviewerSandboxNamesTheOwnFactoryFoldersFirstAndOnce(t *testing.T) {
	for _, spec := range []session.Spec{worker(), reviewerSpec()} {
		t.Setenv("HOME", t.TempDir())
		userHome := os.Getenv("HOME")
		home := filepath.Join(userHome, ".sfy", "factories", "web")
		if err := os.MkdirAll(home, 0o700); err != nil {
			t.Fatal(err)
		}
		p := claude.New(config.Config{}, home, bin, []string{home})

		command(t, p, spec)

		deny := readSettings(t, home, spec.Name).Sandbox.Filesystem.DenyRead
		want := []string{
			filepath.Join(home, "sessions"), filepath.Join(home, "private"),
			filepath.Join(userHome, ".sfy", "sessions"), filepath.Join(userHome, ".sfy", "private"),
			filepath.Join(userHome, ".sfy", "archived-factories"), filepath.Join(userHome, ".sfy", "tmp"),
		}
		if !slices.Equal(deny, want) {
			t.Errorf("%s denyRead = %v, want %v", spec.Name, deny, want)
		}
	}
}

func TestSandboxOpensOnlyTheSessionsOwnTempFolder(t *testing.T) {
	const own = "/no-such-home/.sfy/tmp/abc123"
	for _, tc := range []struct {
		name, goos, tempDir string
		allowRead           []string
		deniedShared        []string
	}{
		{name: "linux", goos: "linux", tempDir: own, allowRead: []string{own}, deniedShared: []string{"/tmp/claude-501"}},
		{name: "darwin", goos: "darwin", tempDir: own, allowRead: []string{own}, deniedShared: []string{"/tmp/claude-501", "/private/tmp/claude-501"}},
		{name: "no folder", goos: "darwin"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			userHome := os.Getenv("HOME")
			home := t.TempDir()
			p := claude.NewForOS(config.Config{}, home, bin, tc.goos, 501)
			spec := worker()
			prepared := claude.Session(p, spec)
			prepared.TempDir = tc.tempDir

			_, err := p.Command(prepared)
			if err != nil {
				t.Fatalf("Command: %s", err)
			}

			files := readSettings(t, home, spec.Name).Sandbox.Filesystem
			if !slices.Equal(files.AllowRead, tc.allowRead) {
				t.Errorf("allowRead = %v, want %v", files.AllowRead, tc.allowRead)
			}
			want := append([]string{
				filepath.Join(home, "sessions"), filepath.Join(home, "private"),
				filepath.Join(userHome, ".sfy", "sessions"), filepath.Join(userHome, ".sfy", "private"),
				filepath.Join(userHome, ".sfy", "archived-factories"), filepath.Join(userHome, ".sfy", "tmp"),
			}, tc.deniedShared...)
			if !slices.Equal(files.DenyRead, want) {
				t.Errorf("denyRead = %v, want %v", files.DenyRead, want)
			}
		})
	}
}

func TestASessionMayReadItsOwnTempFolderAndAWorkerMayEditIt(t *testing.T) {
	// The session's folder lies below a link, so it has a second, resolved spelling.
	root := config.CanonicalPath(t.TempDir())
	resolved := filepath.Join(root, "real", "abc123")
	if err := os.MkdirAll(resolved, 0o700); err != nil {
		t.Fatalf("MkdirAll: %s", err)
	}
	if err := os.Symlink("real", filepath.Join(root, "link")); err != nil {
		t.Fatalf("Symlink: %s", err)
	}
	own := filepath.Join(root, "link", "abc123")
	task := []string{"Read(//state/tasks/t1/task.md)", "Read(//state/tasks/t1/shared/**)"}
	read, edit := "Read(/"+own+"/**)", "Edit(/"+own+"/**)"
	readResolved, editResolved := "Read(/"+resolved+"/**)", "Edit(/"+resolved+"/**)"
	for _, tc := range []struct {
		name, goos, tempDir string
		spec                session.Spec
		rules               []string
	}{
		{name: "linux worker", goos: "linux", tempDir: own, spec: worker(), rules: []string{read, edit}},
		{name: "linux reviewer", goos: "linux", tempDir: own, spec: reviewerSpec(), rules: []string{read}},
		{name: "darwin worker", goos: "darwin", tempDir: own, spec: worker(), rules: []string{read, edit, readResolved, editResolved}},
		{name: "darwin reviewer", goos: "darwin", tempDir: own, spec: reviewerSpec(), rules: []string{read, readResolved}},
		{name: "worker with no folder", goos: "darwin", spec: worker()},
		{name: "reviewer with no folder", goos: "linux", spec: reviewerSpec()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			home := t.TempDir()
			p := claude.NewForOS(config.Config{}, home, bin, tc.goos, 501)
			prepared := claude.Session(p, tc.spec)
			prepared.TempDir = tc.tempDir

			_, err := p.Command(prepared)
			if err != nil {
				t.Fatalf("Command: %s", err)
			}

			perms := readSettings(t, home, tc.spec.Name).Permissions
			files := slices.DeleteFunc(perms.Allow, func(r string) bool {
				return !strings.HasPrefix(r, "Read(") && !strings.HasPrefix(r, "Edit(")
			})
			if want := slices.Concat(task, tc.rules); !slices.Equal(files, want) {
				t.Errorf("file allow rules = %v, want %v", files, want)
			}
			wantDeny := []string{"AskUserQuestion", "Edit", "Write", "NotebookEdit", "Bash(git push*)", "Bash(git -* push*)"}
			if tc.spec.Kind == "reviewer" && !slices.Equal(perms.Deny, wantDeny) {
				t.Errorf("deny = %v, want %v", perms.Deny, wantDeny)
			}
		})
	}
}

func TestCommandRefusesAWorkerOrReviewerWithoutATaskFile(t *testing.T) {
	for _, spec := range []session.Spec{worker(), reviewerSpec()} {
		spec.TaskFile = ""
		p, home := setup(t, bin)

		if _, err := p.Command(claude.Session(p, spec)); err == nil {
			t.Errorf("%s: Command accepted a spec with no task file", spec.Name)
		}
		if _, err := os.Stat(settingsPath(home, spec.Name)); err == nil {
			t.Errorf("%s: Command wrote settings", spec.Name)
		}
	}
	p, _ := setup(t, bin)
	command(t, p, leadSpec())
}

// sandboxed returns the settings of a worker and a reviewer, keyed by session name.
func sandboxed(t *testing.T) map[string]settings {
	t.Helper()
	out := map[string]settings{}
	for _, spec := range []session.Spec{worker(), reviewerSpec()} {
		p, home := setupSandbox(t)
		command(t, p, spec)
		out[spec.Name] = readSettings(t, home, spec.Name)
	}
	return out
}

func TestWorkerAndReviewerSandboxFlagsFailClosed(t *testing.T) {
	for name, s := range sandboxed(t) {
		sb := s.Sandbox
		if sb == nil || !sb.Enabled || !sb.FailIfUnavailable || !sb.AutoAllowBashIfSandboxed || sb.AllowUnsandboxedCommands {
			t.Errorf("%s sandbox = %+v", name, sb)
		}
	}
}

func TestWorkerAndReviewerSandboxPathsComeFromConfig(t *testing.T) {
	for name, s := range sandboxed(t) {
		// The first entry hides the session folders, which hold every session's token.
		deny := s.Sandbox.Filesystem.DenyRead
		if len(deny) < 2 || filepath.Base(deny[0]) != "sessions" || !slices.Equal(deny[len(deny)-2:], []string{"~/.ssh", "~/.aws"}) {
			t.Errorf("%s denyRead = %v", name, s.Sandbox.Filesystem.DenyRead)
		}
		if !slices.Equal(s.Sandbox.Filesystem.AllowWrite, []string{"~/Library/Caches", "~/go/pkg/mod"}) {
			t.Errorf("%s allowWrite = %v", name, s.Sandbox.Filesystem.AllowWrite)
		}
	}
}

func TestWorkerAndReviewerAcceptEditsAndFetchAnyDomain(t *testing.T) {
	for name, s := range sandboxed(t) {
		if s.Permissions.DefaultMode != "acceptEdits" {
			t.Errorf("%s defaultMode = %q", name, s.Permissions.DefaultMode)
		}
		if !slices.Contains(s.Permissions.Allow, "WebFetch(domain:*)") {
			t.Errorf("%s allow lacks WebFetch: %v", name, s.Permissions.Allow)
		}
		if !slices.Contains(s.Permissions.Allow, "WebSearch") {
			t.Errorf("%s allow lacks WebSearch: %v", name, s.Permissions.Allow)
		}
	}
}

func TestSandboxReachesTLSTrustServiceOnMacOnly(t *testing.T) {
	for goos, want := range map[string]bool{"darwin": true, "linux": false} {
		for _, spec := range []session.Spec{worker(), reviewerSpec()} {
			t.Setenv("HOME", t.TempDir())
			home := t.TempDir()
			p := claude.NewForOS(config.Config{}, home, bin, goos, 501)
			command(t, p, spec)
			s := readSettings(t, home, spec.Name)
			if s.Sandbox.WeakerNetworkIsolation != want {
				t.Errorf("%s on %s: enableWeakerNetworkIsolation = %v, want %v", spec.Name, goos, s.Sandbox.WeakerNetworkIsolation, want)
			}
		}
	}
}

func TestSandboxAllowsUnixSocketsInItsTempFolderOnMacOnly(t *testing.T) {
	// No folder lies at this path, so it has no second, resolved spelling.
	const own = "/no-such-home/.sfy/tmp/abc123"
	for _, tc := range []struct {
		goos, tempDir string
		sockets       []string
	}{
		{goos: "darwin", tempDir: own, sockets: []string{own}},
		{goos: "darwin", sockets: []string{"/tmp/claude-501", "/private/tmp/claude-501"}},
		{goos: "linux", tempDir: own},
	} {
		for _, spec := range []session.Spec{worker(), reviewerSpec()} {
			t.Setenv("HOME", t.TempDir())
			home := t.TempDir()
			p := claude.NewForOS(config.Config{}, home, bin, tc.goos, 501)
			prepared := claude.Session(p, spec)
			prepared.TempDir = tc.tempDir
			_, err := p.Command(prepared)
			if err != nil {
				t.Fatalf("Command: %s", err)
			}
			s := readSettings(t, home, spec.Name)
			if !slices.Equal(s.Sandbox.Network.AllowUnixSockets, tc.sockets) {
				t.Errorf("%s on %s: allowUnixSockets = %v, want %v", spec.Name, tc.goos, s.Sandbox.Network.AllowUnixSockets, tc.sockets)
			}
		}
	}
}

func TestOnlyWorkersAndReviewersUseTheirTempFolder(t *testing.T) {
	both := []string{"CLAUDE_CODE_TMPDIR=/sfy/tmp/abc123", "TMPDIR=/sfy/tmp/abc123"}
	p, _ := setupSandbox(t)
	want := map[string][]string{"worker": both, "reviewer": both, "lead": nil}
	for _, spec := range []session.Spec{worker(), reviewerSpec(), leadSpec()} {
		s := claude.Session(p, spec)
		s.TempDir = "/sfy/tmp/abc123"

		cmd, err := p.Command(s)
		if err != nil {
			t.Fatalf("Command: %s", err)
		}

		if !slices.Equal(cmd.Env, want[spec.Kind]) {
			t.Errorf("%s: Env %q, want %q", spec.Name, cmd.Env, want[spec.Kind])
		}
	}
}

func TestLeadSettingsHaveNoSandbox(t *testing.T) {
	p, home := setupSandbox(t)
	command(t, p, leadSpec())

	s := readSettings(t, home, "lead")

	if s.Sandbox != nil || slices.Contains(s.Permissions.Allow, "WebFetch(domain:*)") {
		t.Fatalf("main got sandbox settings: %+v", s)
	}
}

func TestCommandCreatesEachAllowWriteFolder(t *testing.T) {
	p, _ := setupSandbox(t)
	command(t, p, worker())

	for _, rel := range []string{"Library/Caches", "go/pkg/mod"} {
		home := os.Getenv("HOME")
		if st, err := os.Stat(filepath.Join(home, rel)); err != nil || !st.IsDir() {
			t.Errorf("%s not created: %v", rel, err)
		}
	}
}

func reviewerSpec() session.Spec {
	spec := worker()
	spec.Name, spec.Kind = "review-t1-1", "reviewer"
	return spec
}

func bashRules(allow []string) []string {
	var out []string
	for _, r := range allow {
		if strings.HasPrefix(r, "Bash(") {
			out = append(out, r)
		}
	}
	slices.Sort(out)
	return out
}

// TestWorkerAndReviewerBashRulesAreExact pins the whole Bash allow set. A broad git rule, a rule from config allow,
// or a git push rule would fail it.
func TestWorkerAndReviewerBashRulesAreExact(t *testing.T) {
	workerWant := []string{"Bash(sfy report *)", "Bash(sfy inbox)"}
	reviewerWant := []string{"Bash(sfy verdict *)", "Bash(sfy report blocked *)", "Bash(sfy inbox)"}
	cases := map[string]struct {
		spec session.Spec
		want []string
	}{
		"worker":   {worker(), workerWant},
		"reviewer": {reviewerSpec(), reviewerWant},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			home := t.TempDir()
			p := claude.New(config.Config{Allow: []string{"git", "make"}}, home, bin, []string{home})
			command(t, p, c.spec)

			got := bashRules(readSettings(t, home, c.spec.Name).Permissions.Allow)

			want := slices.Clone(c.want)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Fatalf("Bash rules\n got %v\nwant %v", got, want)
			}
		})
	}
}

func TestWorkerAndReviewerSandboxExcludesOnlyTheirSfyCommands(t *testing.T) {
	for name, s := range sandboxed(t) {
		want := []string{"sfy report *", "sfy inbox"}
		if name == "review-t1-1" {
			want = []string{"sfy verdict *", "sfy report blocked *", "sfy inbox"}
		}
		if got := s.Sandbox.ExcludedCommands; !slices.Equal(got, want) {
			t.Errorf("%s excludedCommands = %v, want %v", name, got, want)
		}
		if slices.Contains(s.Sandbox.ExcludedCommands, "sfy *") || slices.Contains(s.Permissions.Allow, "Bash(sfy *)") {
			t.Errorf("%s has the wide sfy rule", name)
		}
	}
}

func TestSessionRulesAddAllowRulesAndExcludedCommandsForOneKind(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	home := t.TempDir()
	cfg := config.Config{SessionRules: map[string]map[string]any{
		"worker": {"allow": []any{"Bash(tool open *)"}, "excluded_commands": []any{"tool *"}},
	}}
	p := claude.New(cfg, home, bin, []string{home})
	w, r := worker(), reviewerSpec()
	command(t, p, w)
	command(t, p, r)

	ws, rs := readSettings(t, home, w.Name), readSettings(t, home, r.Name)

	if !slices.Contains(ws.Permissions.Allow, "Bash(tool open *)") {
		t.Errorf("worker allow lacks the extra rule: %v", ws.Permissions.Allow)
	}
	if got := ws.Sandbox.ExcludedCommands; !slices.Equal(got, []string{"sfy report *", "sfy inbox", "tool *"}) {
		t.Errorf("worker excludedCommands = %v", got)
	}
	if slices.Contains(rs.Permissions.Allow, "Bash(tool open *)") || slices.Contains(rs.Sandbox.ExcludedCommands, "tool *") {
		t.Errorf("reviewer got the worker rules: %+v", rs)
	}
}

func TestATasksUnsandboxedCommandsGetAnAllowRuleAndLeaveTheSandbox(t *testing.T) {
	cases := map[string]struct {
		spec          session.Spec
		wantExcluded  []string
		wantBashRules []string
	}{
		"worker": {
			spec:          worker(),
			wantExcluded:  []string{"sfy report *", "sfy inbox", "make test", "docker compose *"},
			wantBashRules: []string{"Bash(sfy report *)", "Bash(sfy inbox)", "Bash(make test)", "Bash(docker compose *)"},
		},
		"reviewer": {
			spec:          reviewerSpec(),
			wantExcluded:  []string{"sfy verdict *", "sfy report blocked *", "sfy inbox", "make test", "docker compose *"},
			wantBashRules: []string{"Bash(sfy verdict *)", "Bash(sfy report blocked *)", "Bash(sfy inbox)", "Bash(make test)", "Bash(docker compose *)"},
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			home := t.TempDir()
			p := claude.New(config.Config{}, home, bin, []string{home})
			spec := c.spec
			spec.UnsandboxedCommands = []string{"make test", "docker compose *"}
			command(t, p, spec)

			s := readSettings(t, home, spec.Name)

			if !slices.Equal(s.Sandbox.ExcludedCommands, c.wantExcluded) {
				t.Errorf("excludedCommands\n got %v\nwant %v", s.Sandbox.ExcludedCommands, c.wantExcluded)
			}
			wantRules := slices.Clone(c.wantBashRules)
			slices.Sort(wantRules)
			if got := bashRules(s.Permissions.Allow); !slices.Equal(got, wantRules) {
				t.Errorf("Bash rules\n got %v\nwant %v", got, wantRules)
			}
		})
	}
}

// table is a settings table with any JSON value.
type table map[string]any

func extraSettings(t *testing.T, kind string, cfg config.Config) table {
	t.Helper()
	home := t.TempDir()
	p := claude.New(cfg, home, bin, []string{home})
	spec := map[string]session.Spec{"lead": leadSpec(), "worker": worker(), "reviewer": reviewerSpec()}[kind]
	command(t, p, spec)
	b, err := os.ReadFile(settingsPath(home, spec.Name))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestSessionSettingsReachOnlyTheirKind(t *testing.T) {
	cfg := config.Config{SessionSettings: map[string]map[string]any{
		"worker":   {"extraKey": "w"},
		"reviewer": {"extraKey": "r", "n": 3},
	}}

	w := extraSettings(t, "worker", cfg)
	if w["extraKey"] != "w" {
		t.Errorf("worker: %v", w["extraKey"])
	}
	if _, ok := w["permissions"]; !ok {
		t.Error("worker lost its permissions")
	}
	r := extraSettings(t, "reviewer", cfg)
	if r["extraKey"] != "r" || r["n"] != float64(3) {
		t.Errorf("reviewer: %v", r)
	}
	if _, ok := extraSettings(t, "lead", cfg)["extraKey"]; ok {
		t.Error("main got a key from another kind")
	}
}

func TestSessionSettingsWriteNestedValuesAsJSON(t *testing.T) {
	cfg := config.Config{SessionSettings: map[string]map[string]any{
		"lead": {"attribution": map[string]any{"commit": "", "pr": ""}, "list": []any{"a", "b"}},
	}}

	got := extraSettings(t, "lead", cfg)

	if obj, ok := got["attribution"].(map[string]any); !ok || obj["commit"] != "" || obj["pr"] != "" {
		t.Errorf("attribution: %v", got["attribution"])
	}
	if arr, ok := got["list"].([]any); !ok || len(arr) != 2 || arr[0] != "a" {
		t.Errorf("list: %v", got["list"])
	}
}

func TestSessionSettingsLeaveTheFileUnchangedWithoutTables(t *testing.T) {
	home := t.TempDir()
	read := func(cfg config.Config) []byte {
		command(t, claude.New(cfg, home, bin, []string{home}), worker())
		b, err := os.ReadFile(settingsPath(home, worker().Name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	plain := read(config.Config{})
	empty := read(config.Config{SessionSettings: map[string]map[string]any{"worker": {}}})

	if string(plain) != string(empty) {
		t.Errorf("files differ:\n%s\n%s", plain, empty)
	}
}

func TestLeadSettingsKeepTheFieldOrderAndNoSuggestionKey(t *testing.T) {
	home := t.TempDir()
	command(t, claude.New(config.Config{}, home, bin, []string{home}), leadSpec())
	b, err := os.ReadFile(settingsPath(home, leadSpec().Name))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(b), "{\n  \"permissions\"") || strings.Contains(string(b), "promptSuggestionEnabled") {
		t.Errorf("main settings changed: %.60s", b)
	}
}

// A /fast in the lead's session writes fastMode to the user's settings, so workers and reviewers set it to false themselves.
func TestWorkerAndReviewerTurnOffPromptSuggestionsAndFastMode(t *testing.T) {
	for _, kind := range []string{"worker", "reviewer"} {
		got := extraSettings(t, kind, config.Config{})
		for _, key := range []string{"promptSuggestionEnabled", "fastMode"} {
			if got[key] != false {
				t.Errorf("%s: %s = %v, want false", kind, key, got[key])
			}
		}
	}
	lead := extraSettings(t, "lead", config.Config{})
	for _, key := range []string{"promptSuggestionEnabled", "fastMode"} {
		if _, ok := lead[key]; ok {
			t.Errorf("main got %s", key)
		}
	}
}

// settingsWith writes a worker's settings with one session_settings.worker table and reads them back.
func settingsWith(t *testing.T, extra table) (settings, table) {
	t.Helper()
	home := t.TempDir()
	cfg := config.Config{SessionSettings: map[string]map[string]any{"worker": extra}}
	command(t, claude.New(cfg, home, bin, []string{home}), worker())
	b, err := os.ReadFile(settingsPath(home, "worker-t1"))
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	return readSettings(t, home, "worker-t1"), raw
}

func TestSessionSettingsDenyAddsARuleAndKeepsSfysDenyRules(t *testing.T) {
	plain, _ := settingsWith(t, map[string]any{})
	s, _ := settingsWith(t, map[string]any{
		"permissions": map[string]any{"deny": []any{"Bash(curl *)"}},
	})

	if want := slices.Concat(plain.Permissions.Deny, []string{"Bash(curl *)"}); !slices.Equal(s.Permissions.Deny, want) {
		t.Errorf("deny %v, want %v", s.Permissions.Deny, want)
	}
}

func TestSessionSettingsKeepSfysValueOnAConflict(t *testing.T) {
	s, _ := settingsWith(t, map[string]any{
		"permissions": map[string]any{"defaultMode": "plan"},
	})

	if s.Permissions.DefaultMode != "acceptEdits" {
		t.Errorf("defaultMode %q, want sfy's acceptEdits", s.Permissions.DefaultMode)
	}
}

func TestSessionSettingsCannotTurnOffDenyInsteadOfPrompting(t *testing.T) {
	s, _ := settingsWith(t, map[string]any{
		"permissions": map[string]any{"denyInsteadOfPrompting": false},
	})

	if d := s.Permissions.DenyInsteadOfPrompting; d == nil || !*d {
		t.Errorf("denyInsteadOfPrompting %v, want sfy's true", d)
	}
}

func TestWorkerAndReviewerDenyInsteadOfPrompting(t *testing.T) {
	unsandboxed := worker()
	unsandboxed.Unsandboxed = true
	for _, spec := range []session.Spec{worker(), reviewerSpec(), unsandboxed} {
		p, home := setupSandbox(t)
		command(t, p, spec)

		if d := readSettings(t, home, spec.Name).Permissions.DenyInsteadOfPrompting; d == nil || !*d {
			t.Errorf("%s (unsandboxed %v) denyInsteadOfPrompting = %v, want true", spec.Name, spec.Unsandboxed, d)
		}
	}
}

func TestLeadSettingsHaveNoDenyInsteadOfPrompting(t *testing.T) {
	p, home := setup(t, bin)
	command(t, p, leadSpec())

	if d := readSettings(t, home, "lead").Permissions.DenyInsteadOfPrompting; d != nil {
		t.Errorf("lead denyInsteadOfPrompting = %v, want no key", *d)
	}
}

func TestSessionSettingsStopHookFollowsSfysStopHook(t *testing.T) {
	extra := map[string]any{"type": "command", "command": "echo done"}
	s, _ := settingsWith(t, map[string]any{
		"hooks": map[string]any{"Stop": []any{map[string]any{"hooks": []any{extra}}}},
	})

	groups := s.Hooks["Stop"]
	if len(groups) != 2 || groups[0].Hooks[0].Command != bin+" hook turn-ended" || groups[1].Hooks[0].Command != "echo done" {
		t.Fatalf("Stop hooks %+v, want sfy's hook and then the extra hook", groups)
	}
}

func TestSessionSettingsSandboxAddsAKeyAndKeepsSfysSandbox(t *testing.T) {
	s, raw := settingsWith(t, map[string]any{
		"sandbox": map[string]any{"enabled": false, "network": map[string]any{"allowedDomains": []any{"example.com"}}},
	})

	if !s.Sandbox.Enabled || !s.Sandbox.FailIfUnavailable {
		t.Errorf("sandbox %+v, want sfy's sandbox on", s.Sandbox)
	}
	box, _ := raw["sandbox"].(map[string]any)
	network, _ := box["network"].(map[string]any)
	if domains, ok := network["allowedDomains"].([]any); !ok || len(domains) != 1 || domains[0] != "example.com" {
		t.Errorf("sandbox.network %v, want the extra allowedDomains", network)
	}
}

func TestSessionSettingsAllowReadFollowsTheSessionsOwnTempFolder(t *testing.T) {
	const own = "/no-such-home/.sfy/tmp/abc123"
	t.Setenv("HOME", t.TempDir())
	home := t.TempDir()
	cfg := config.Config{SessionSettings: map[string]map[string]any{"worker": {
		"sandbox": map[string]any{"filesystem": map[string]any{"allowRead": []any{"/opt/data"}}},
	}}}
	p := claude.New(cfg, home, bin, []string{home})
	spec := worker()
	prepared := claude.Session(p, spec)
	prepared.TempDir = own

	_, err := p.Command(prepared)
	if err != nil {
		t.Fatalf("Command: %s", err)
	}

	got := readSettings(t, home, spec.Name).Sandbox.Filesystem.AllowRead
	if want := []string{own, "/opt/data"}; !slices.Equal(got, want) {
		t.Errorf("allowRead = %v, want %v", got, want)
	}
}

func TestConfigOverridesPromptSuggestionDefault(t *testing.T) {
	cfg := config.Config{SessionSettings: map[string]map[string]any{
		"worker":   {"promptSuggestionEnabled": true},
		"reviewer": {"promptSuggestionEnabled": true},
	}}
	for _, kind := range []string{"worker", "reviewer"} {
		if got := extraSettings(t, kind, cfg)["promptSuggestionEnabled"]; got != true {
			t.Errorf("%s: promptSuggestionEnabled = %v, want true", kind, got)
		}
	}
}
