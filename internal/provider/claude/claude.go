// Package claude starts Claude Code sessions with sfy's hooks and permissions.
package claude

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/provider"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

// EnvPrefixes lists the prefixes of the variables that Claude Code reads, which the sfy process passes on to its sessions.
var EnvPrefixes = []string{"ANTHROPIC_", "CLAUDE_"}

type adapter struct {
	cfg    config.Config
	home   string
	sfyBin string
	// layers are the folders that the sessions' skills come from, lowest first, as config.Layers returns them.
	layers []string
	goos   string
	uid    int
	sys    system
	// readers is a pointer, so each copy of the adapter shares the read offsets.
	readers *readers
}

// New returns the adapter for Claude Code. The hooks in each session run sfyBin, and their skills come from layers.
// CONTRACT: the sfy process picks an adapter by the provider setting, so New returns the interface.
func New(cfg config.Config, home, sfyBin string, layers []string) provider.Provider {
	return adapter{cfg: cfg, home: home, sfyBin: sfyBin, layers: layers, goos: runtime.GOOS, uid: os.Getuid(), sys: realSystem(), readers: &readers{bySession: map[string]followed{}}}
}

type hook struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	// Timeout is in seconds. A slow sfy process must not stall the agent.
	Timeout int `json:"timeout"`
	// AsyncRewake runs the hook in the background. Exit code 2 gives its stderr to the agent and starts a turn, also when the session is idle.
	AsyncRewake bool `json:"asyncRewake,omitempty"`
}

type hookGroup struct {
	Matcher string `json:"matcher,omitempty"`
	Hooks   []hook `json:"hooks"`
}

type filesystem struct {
	DenyRead []string `json:"denyRead"`
	// AllowRead opens paths inside a denied folder. sfy puts only the session's own temporary folder there, when it has one.
	AllowRead  []string `json:"allowRead,omitempty"`
	AllowWrite []string `json:"allowWrite"`
}

// sandbox is Claude Code's sandbox block. Workers and reviewers get it, and the lead does not.
type sandbox struct {
	Enabled                  bool       `json:"enabled"`
	FailIfUnavailable        bool       `json:"failIfUnavailable"`
	AutoAllowBashIfSandboxed bool       `json:"autoAllowBashIfSandboxed"`
	AllowUnsandboxedCommands bool       `json:"allowUnsandboxedCommands"`
	Filesystem               filesystem `json:"filesystem"`
	ExcludedCommands         []string   `json:"excludedCommands"`
	// WeakerNetworkIsolation lets macOS commands reach the system TLS trust service, which Go tools need.
	WeakerNetworkIsolation bool `json:"enableWeakerNetworkIsolation,omitempty"`
	// Network lists the Unix sockets that sandboxed commands may use. Claude Code reads it on macOS only.
	Network *network `json:"network,omitempty"`
}

type network struct {
	AllowUnixSockets []string `json:"allowUnixSockets"`
}

type permissions struct {
	DefaultMode string `json:"defaultMode,omitempty"`
	// A worker or a reviewer has nobody to answer a dialog. Claude Code then denies the call when the sfy hook gives no decision.
	DenyInsteadOfPrompting bool     `json:"denyInsteadOfPrompting,omitempty"`
	Allow                  []string `json:"allow"`
	Deny                   []string `json:"deny"`
}

// values is a table of settings keys with any JSON or TOML value, such as a session_settings table.
type values map[string]any

type settings struct {
	Sandbox     *sandbox               `json:"sandbox,omitempty"`
	Permissions permissions            `json:"permissions"`
	Hooks       map[string][]hookGroup `json:"hooks"`
}

var sessionName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Command writes the session's settings file and returns the command that starts claude.
func (a adapter) Command(s provider.Session) (provider.Command, error) {
	spec := s.Spec
	switch spec.Kind {
	case "lead", "worker", "reviewer":
	default:
		return provider.Command{}, fmt.Errorf("claude: unknown session kind %q", spec.Kind)
	}
	if spec.Kind != "lead" && spec.TaskFile == "" {
		return provider.Command{}, fmt.Errorf("claude: %s has no task file", spec.Name)
	}
	if !sessionName.MatchString(spec.Name) {
		return provider.Command{}, fmt.Errorf("claude: bad session name %q", spec.Name)
	}
	// A failed resume must leave the session's files and token as they are.
	if spec.Resume && !a.Resumes(spec) {
		return provider.Command{}, &NoConversationError{Name: spec.Name}
	}
	prompt := spec.Prompt
	if spec.ResumePrompt != "" && a.Resumes(spec) {
		prompt = spec.ResumePrompt
	}
	roleText := s.Role
	if a.cfg.LeavesOutRepoSettings() && spec.Kind != "lead" {
		roleText = strings.TrimRight(roleText, "\n") + "\n\n" + repoRules
	}
	message, role := textIn(s.Folder, "first-message.md", prompt), textIn(s.Folder, "role.md", roleText)
	// Claude Code puts its own files and the TMPDIR of sandboxed commands below CLAUDE_CODE_TMPDIR.
	// Commands outside the sandbox inherit TMPDIR.
	var env []string
	if spec.Kind != "lead" && s.TempDir != "" {
		env = []string{"CLAUDE_CODE_TMPDIR=" + s.TempDir, "TMPDIR=" + s.TempDir}
	}
	path, err := a.writeSettings(spec, s.Folder, s.TempDir, message, role)
	if err != nil {
		return provider.Command{}, err
	}
	for _, t := range []sessionText{message, role} {
		if err := t.save(); err != nil {
			return provider.Command{}, err
		}
	}
	if err := removeStaleNote(a.home, spec.Name); err != nil {
		return provider.Command{}, err
	}
	argv := []string{a.claudeCommand(), "--name", spec.Name, "--model", spec.Model}
	if spec.Kind == "lead" {
		// A resumed conversation otherwise keeps the system prompt of its first start.
		argv = append(argv, "--system-prompt-snapshot", "off")
	} else {
		// The lead gets no permission flag, so claude uses the operator's own default mode.
		argv = append(argv, "--permission-mode", "acceptEdits")
	}
	if a.cfg.LeavesOutRepoSettings() {
		// Claude Code then reads no project or local settings, and only the tool servers of --mcp-config, which sfy does not pass.
		argv = append(argv, "--setting-sources", "user", "--strict-mcp-config")
	}
	argv = append(argv, "--settings", path)
	argv = append(argv, role.role()...)
	// The lead gets the skills too, because it runs in the working folder and sees no skill in the factory folder.
	plugin, err := a.pluginArgs(filepath.Dir(path))
	if err != nil {
		return provider.Command{}, err
	}
	argv = append(argv, plugin...)
	conversation, err := a.conversation(spec)
	if err != nil {
		return provider.Command{}, err
	}
	argv = append(argv, conversation...)
	// CLAUDE_CONFIG_DIR is the only variable that a subscription login needs, and only when it is set.
	return provider.Command{Argv: append(argv, message.message()), Keep: []string{"CLAUDE_CONFIG_DIR"}, Env: env}, nil
}

// rulesKey returns the name that the session's session_rules and session_settings tables have: its agent, or its kind.
func rulesKey(spec session.Spec) string {
	if spec.Agent != "" {
		return spec.Agent
	}
	return spec.Kind
}

// own returns the agent's own list when it has one, and the factory's list otherwise.
func own(list *[]string, factory []string) []string {
	if list != nil {
		return *list
	}
	return factory
}

// writeSettings creates the session folder dir and writes the session's settings file there. It returns the file's path.
// The session may read the file of each long text of texts without a prompt, and may not edit it.
// tempDir is the session's own temporary folder, or empty.
func (a adapter) writeSettings(spec session.Spec, dir, tempDir string, texts ...sessionText) (string, error) {
	allow, err := a.allow(spec)
	if err != nil {
		return "", fmt.Errorf("claude: %w", err)
	}
	extra, err := expandSettings(a.extraSettings(spec.Kind, rulesKey(spec)), a.home)
	if err != nil {
		return "", fmt.Errorf("claude: %w", err)
	}
	s := settings{
		Permissions: permissions{Allow: allow, Deny: deny(spec)},
		Hooks: map[string][]hookGroup{
			"Stop":              {{Hooks: []hook{a.hook("turn-ended")}}},
			"PermissionRequest": {{Hooks: []hook{a.hook("permission")}}},
			"Notification":      {{Matcher: "idle_prompt", Hooks: []hook{a.hook("idle")}}},
			"UserPromptSubmit":  {{Hooks: []hook{a.hook("busy")}}},
			// SessionStart asks Claude Code to watch the note file. FileChanged then wakes the agent with the file's text.
			"SessionStart": {{Hooks: []hook{a.hook("note-watch")}}},
			// A folder change replaces the watch set with the one that CwdChanged hooks return, so this hook returns it again.
			"CwdChanged":  {{Hooks: []hook{a.hook("note-watch")}}},
			"FileChanged": {{Hooks: []hook{a.rewakeHook("note")}}},
		},
	}
	for _, t := range texts {
		if t.long {
			s.Permissions.Allow = append(s.Permissions.Allow, "Read("+rulePath(t.path)+")")
			s.Permissions.Deny = append(s.Permissions.Deny, "Edit("+rulePath(t.path)+")")
		}
	}
	// The Read and Write tools follow the permission rules and not the sandbox. Claude Code applies an Edit rule to Write too.
	for _, p := range a.tempDirPaths(tempDir) {
		s.Permissions.Allow = append(s.Permissions.Allow, "Read("+rulePath(p)+"/**)")
		if spec.Kind == "worker" {
			s.Permissions.Allow = append(s.Permissions.Allow, "Edit("+rulePath(p)+"/**)")
		}
	}
	s.Permissions.DenyInsteadOfPrompting = spec.Kind != "lead"
	// The working hook runs before every tool call. It makes sfy see a running turn again.
	s.Hooks["PreToolUse"] = []hookGroup{{Hooks: []hook{a.preToolUseHook("working")}}}
	switch {
	case spec.Kind == "lead":
		rules, err := a.pageRules()
		if err != nil {
			return "", err
		}
		s.Permissions.Deny = append(s.Permissions.Deny, rules...)
		// The merge guard blocks a hand push, merge or rebase in a no-merge repo. sfy task integrate refuses there too.
		s.Hooks["PreToolUse"] = append(s.Hooks["PreToolUse"], hookGroup{Matcher: "Bash", Hooks: []hook{a.preToolUseHook("merge-guard")}})
		// The tool-done hook runs after every tool call. It tells sfy that a prompt of the call closed.
		s.Hooks["PostToolUse"] = []hookGroup{{Hooks: []hook{a.hook("tool-done")}}}
	case spec.Unsandboxed:
		// An agent outside the sandbox runs only the commands that its allow rules name.
		s.Permissions.DefaultMode = "acceptEdits"
	default:
		excluded := slices.Concat(pushCommands(spec.PushBranch), a.rules(rulesKey(spec), excludedCommandsKey), spec.ExcludedCommands, spec.UnsandboxedCommands)
		if err := a.sandboxFor(&s, spec, tempDir, excluded); err != nil {
			return "", err
		}
	}
	b, err := marshalSettings(s, extra)
	if err != nil {
		return "", fmt.Errorf("claude: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("claude: %w", err)
	}
	// The new session has to prove its hooks, so the marker of an earlier session goes.
	if err := os.Remove(filepath.Join(dir, "hooks-ready")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("claude: %w", err)
	}
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, append(b, '\n'), 0o600); err != nil {
		return "", fmt.Errorf("claude: %w", err)
	}
	return path, nil
}

// extraSettings returns the extra top-level keys for a session kind, from the session_settings table of key.
// Workers and reviewers get prompt suggestions and fast mode off unless the table sets them, because a /fast in the lead sets fastMode user-wide.
func (a adapter) extraSettings(kind, key string) values {
	configured := a.cfg.SessionSettings[key]
	if kind == "lead" {
		return configured
	}
	extra := map[string]any{"promptSuggestionEnabled": false, "fastMode": false}
	for k, v := range configured {
		extra[k] = v
	}
	return extra
}

// marshalSettings encodes s. Without extra keys the output is the struct's own encoding.
// With extra keys, the output holds sfy's keys merged with the extra keys through mergeExtra, sorted by name.
func marshalSettings(s settings, extra values) ([]byte, error) {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil || len(extra) == 0 {
		return b, err
	}
	var merged map[string]any
	if err := json.Unmarshal(b, &merged); err != nil {
		return nil, err
	}
	// The round trip gives the TOML values the shapes that JSON decoding gives, such as []any for every list.
	eb, err := json.Marshal(extra)
	if err != nil {
		return nil, err
	}
	var plain map[string]any
	if err := json.Unmarshal(eb, &plain); err != nil {
		return nil, err
	}
	mergeExtra(merged, plain, "")
	return json.MarshalIndent(merged, "", "  ")
}

// mergeExtra adds the extra keys to sfy's own settings, and sfy's value wins where both set a key.
// Tables merge at every depth. A list whose path appendsExtra accepts gets the extra entries after sfy's.
func mergeExtra(own, extra values, path string) {
	for k, v := range extra {
		key := k
		if path != "" {
			key = path + "." + k
		}
		cur, taken := own[k]
		if !taken {
			own[k] = v
			continue
		}
		ownList, ownIsList := cur.([]any)
		extraList, extraIsList := v.([]any)
		if ownIsList && extraIsList && appendsExtra(key) {
			own[k] = append(ownList, extraList...)
			continue
		}
		ownTable, ownIsTable := cur.(map[string]any)
		extraTable, extraIsTable := v.(map[string]any)
		if ownIsTable && extraIsTable {
			mergeExtra(ownTable, extraTable, key)
		}
	}
}

// appendsExtra reports whether the list at a settings key path takes extra entries after sfy's own.
func appendsExtra(key string) bool {
	if key == "permissions.allow" || key == "permissions.deny" || key == "sandbox.filesystem.allowRead" {
		return true
	}
	event, ok := strings.CutPrefix(key, "hooks.")
	return ok && !strings.Contains(event, ".")
}

// sandboxFor turns on the sandbox for s, with no fallback to unsandboxed commands. The excluded patterns run outside it.
// A Linux sandbox ignores a write path that does not exist, so each one is created first.
func (a adapter) sandboxFor(s *settings, spec session.Spec, tempDir string, excluded []string) error {
	allowWrite, denyRead := own(spec.AllowWrite, a.cfg.AllowWrite), own(spec.DenyRead, a.cfg.DenyRead)
	for _, p := range allowWrite {
		dir, err := expandHome(p)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("claude: %w", err)
		}
	}
	deny, err := a.hiddenFolders()
	if err != nil {
		return err
	}
	s.Sandbox = &sandbox{
		Enabled: true, FailIfUnavailable: true, AutoAllowBashIfSandboxed: true,
		Filesystem: filesystem{
			DenyRead:   append(deny, denyRead...),
			AllowWrite: append([]string{}, allowWrite...),
		},
	}
	// The Claude Code sessions of the user share this temp folder when they have no folder of their own.
	shared := []string{fmt.Sprintf("/tmp/claude-%d", a.uid)}
	if a.goos == "darwin" {
		// macOS names /tmp as /private/tmp, and a rule for a missing folder matches only its own spelling.
		shared = append(shared, "/private"+shared[0])
	}
	if tempDir != "" {
		s.Sandbox.Filesystem.AllowRead = []string{tempDir}
		s.Sandbox.Filesystem.DenyRead = append(s.Sandbox.Filesystem.DenyRead, shared...)
	}
	// Go programs on macOS verify certificates through a system service that the full network isolation blocks.
	s.Sandbox.WeakerNetworkIsolation = a.goos == "darwin"
	if a.goos == "darwin" {
		// Go tests bind sockets in their temp folder, which is the session's folder when it has one.
		// allowUnixSockets takes a folder as a prefix and stays narrower than allowAllUnixSockets.
		sockets := shared
		if tempDir != "" {
			sockets = a.tempDirPaths(tempDir)
		}
		s.Sandbox.Network = &network{AllowUnixSockets: sockets}
	}
	// The sandbox blocks the sfy socket, so the sfy commands run outside it. The allow rules keep the excluded calls narrow.
	s.Sandbox.ExcludedCommands = append(sfyRules(spec.Kind), excluded...)
	s.Permissions.DefaultMode = "acceptEdits"
	// Search engines block WebFetch as a bot, so a session needs WebSearch to find a URL. Both are read-only.
	s.Permissions.Allow = append(s.Permissions.Allow, "WebFetch(domain:*)", "WebSearch")
	return nil
}

// tempDirPaths returns the paths that rules name the session's temporary folder by, or none when tempDir is empty.
func (a adapter) tempDirPaths(tempDir string) []string {
	switch {
	case tempDir == "":
		return nil
	case a.goos == "darwin":
		// macOS matches the resolved path, which differs when a folder above is a link.
		return slices.Compact([]string{tempDir, config.CanonicalPath(tempDir)})
	}
	return []string{tempDir}
}

// hiddenFolders lists the sessions and private folders of the session's own factory first, then the rest of config.HiddenFolders.
// A token of another factory's lead would let a session send as that lead, and a private folder holds files that no worker may read.
func (a adapter) hiddenFolders() ([]string, error) {
	userHome, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("claude: %w", err)
	}
	out := []string{filepath.Join(a.home, "sessions"), filepath.Join(a.home, config.PrivateFolder)}
	for _, f := range config.HiddenFolders(userHome) {
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out, nil
}

// pageRules returns the lead's deny rules for the pages folder in each private folder of hiddenFolders.
// Claude Code checks deny rules before allow rules, so no allow rule of sfy or of a layer opens these folders.
// Claude Code checks output redirections, tee and NotebookEdit against Edit rules only, so each folder gets both rules.
func (a adapter) pageRules() ([]string, error) {
	hidden, err := a.hiddenFolders()
	if err != nil {
		return nil, err
	}
	var rules []string
	for _, f := range hidden {
		if filepath.Base(f) == config.PrivateFolder {
			path := rulePath(filepath.Join(f, config.PagesFolder)) + "/**"
			rules = append(rules, "Read("+path+")", "Edit("+path+")")
		}
	}
	return rules, nil
}

func expandHome(p string) (string, error) {
	rest, ok := strings.CutPrefix(p, "~/")
	if !ok {
		return p, nil
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("claude: %w", err)
	}
	return filepath.Join(h, rest), nil
}

// hook builds a command hook. Claude Code runs the command through a shell, so a binary path with spaces is quoted.
func (a adapter) hook(event string) hook {
	return hook{Type: "command", Command: shellWord(a.sfyBin) + " hook " + event, Timeout: 10}
}

// preToolUseHook gets 60 seconds, because Claude Code refuses a tool call whose hook does not finish, and a busy machine starts sfy slowly.
func (a adapter) preToolUseHook(event string) hook {
	h := a.hook(event)
	h.Timeout = 60
	return h
}

// rewakeHook builds a command hook that runs in the background and wakes the agent when it exits with code 2.
func (a adapter) rewakeHook(event string) hook {
	h := a.hook(event)
	h.AsyncRewake = true
	return h
}

var safeWord = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

func shellWord(s string) string {
	if safeWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (a adapter) allow(spec session.Spec) ([]string, error) {
	rules := []string{}
	if spec.Kind == "lead" {
		for _, c := range a.cfg.Allow {
			rules = append(rules, "Bash("+c+" *)")
		}
	}
	for _, c := range pushCommands(spec.PushBranch) {
		rules = append(rules, "Bash("+c+")")
	}
	configured, err := expandRules(slices.Concat(a.rules(rulesKey(spec), allowKey), spec.Allow), a.home)
	if err != nil {
		return nil, err
	}
	rules = append(rules, configured...)
	for _, c := range spec.UnsandboxedCommands {
		rules = append(rules, "Bash("+c+")")
	}
	// Agents run sfy by its name on the PATH, and the hooks run it by its full path.
	// Hooks run from the settings and need no rule. Agents run sfy by its name on the PATH.
	if spec.Kind == "lead" {
		rules = append(rules, "Bash("+a.sfyBin+" *)", "Bash(sfy *)")
		rules = append(rules, a.leadReads()...)
	} else {
		for _, c := range sfyRules(spec.Kind) {
			rules = append(rules, "Bash("+c+")")
		}
		// The rules name the task file and the task's shared folder, so a session reads no other task's files.
		// Shell commands can read them without a sandbox rule.
		rules = append(rules, "Read("+rulePath(spec.TaskFile)+")")
		// An empty SharedDir would give the rule Read(/**).
		if spec.SharedDir != "" {
			rules = append(rules, "Read("+rulePath(spec.SharedDir)+"/**)")
		}
	}
	return rules, nil
}

// sfyRules lists the sfy commands that a worker or a reviewer may run, as command patterns.
// The same patterns run outside the sandbox, because the sandbox blocks the sfy socket.
// A wider pattern such as "sfy *" would let sfy run start any command outside the sandbox.
func sfyRules(kind string) []string {
	switch kind {
	case "worker":
		return []string{"sfy report *", "sfy inbox"}
	case "reviewer":
		return []string{"sfy verdict *", "sfy report blocked *", "sfy inbox"}
	}
	return nil
}

// pushCommands returns the two commands that push branch, as exact command patterns. It returns nil for an empty branch.
// The patterns hold no star, because git forbids a star in a branch name and so a branch cannot widen them.
func pushCommands(branch string) []string {
	if branch == "" {
		return nil
	}
	return []string{"git push origin " + branch, "git push --force-with-lease origin " + branch}
}

// leadReads lets the lead read the factory folder without a prompt and list folders. It gets no cat rule, because a rule matches the command text and cannot limit a path.
func (a adapter) leadReads() []string {
	return []string{"Read(" + rulePath(a.home) + "/**)", "Bash(ls *)"}
}

// pushAny denies every git push that starts with push, so a reviewer cannot push.
// A deny rule beats the sandbox's auto-approval and any allow rule from the config.
const pushAny = "Bash(git push*)"

// pushWithGitOptions denies a push that starts with a git option, as in git -C . push or git -c a=b push.
const pushWithGitOptions = "Bash(git -* push*)"

// deny returns the deny rules of a session's kind. The lead has none for its kind, and its merge guard hook limits no-merge repos.
// A worker gets no git push rule, because it pushes its own branch when sfy asks after a pass.
func deny(spec session.Spec) []string {
	rules := []string{}
	switch spec.Kind {
	case "reviewer":
		// A reviewer agent of the process whose permissions keep edit may edit, and any other reviewer may not.
		if spec.Agent != "" && !spec.ReadOnly {
			return []string{"AskUserQuestion", pushAny, pushWithGitOptions}
		}
		return []string{"AskUserQuestion", "Edit", "Write", "NotebookEdit", pushAny, pushWithGitOptions}
	case "worker":
		rules = append(rules, "AskUserQuestion")
		if spec.ReadOnly {
			rules = append(rules, "Edit", "Write", "NotebookEdit")
		}
		for _, p := range spec.Protected {
			p = rulePath(p)
			// Claude Code applies an Edit rule to Write and NotebookEdit too. The second rule covers a folder's files.
			rules = append(rules, "Edit("+p+")", "Edit("+strings.TrimSuffix(p, "/")+"/**)")
		}
	}
	return rules
}

// rulePath writes a path in the rule syntax. An absolute path starts with two slashes, and a relative path stays relative to the session's folder.
func rulePath(p string) string {
	if strings.HasPrefix(p, "/") {
		return "/" + p
	}
	return strings.TrimPrefix(p, "./")
}

// claudeCommand returns the path of claude when it lies off PATH, and the plain name otherwise.
func (a adapter) claudeCommand() string {
	if _, err := a.sys.lookPath("claude"); err == nil {
		return "claude"
	}
	if p, ok := a.claudePath(); ok {
		return p
	}
	return "claude"
}
