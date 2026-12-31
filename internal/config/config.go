// Package config loads config.d/*.toml and config.toml from the machine layer and the factory folder.
package config

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/JacobJNilsson/simple-factory/internal/process"
)

// Models names the model of each kind of agent.
type Models struct {
	Lead     string `toml:"lead"`
	Worker   string `toml:"worker"`
	Reviewer string `toml:"reviewer"`
}

// Config holds the settings from the spec's configuration table.
type Config struct {
	ReviewRounds  int `toml:"review_rounds"`
	MaxWorkers    int `toml:"max_workers"`
	ResendMinutes int `toml:"resend_minutes"`
	// QuickList is true when a task may start in the list quick, which has no review.
	QuickList bool `toml:"quick_list"`
	// MaxWorkersMachine caps the active tasks of all factories on this machine together. sfy starts a queued task only below it.
	MaxWorkersMachine int `toml:"max_workers_machine"`
	// NoteFallbackAfter is how long a queued note may stay unread before sfy types it into an idle pane.
	NoteFallbackAfter time.Duration `toml:"note_fallback_after"`
	// CheckTimeout is how long a task's check command may run before sfy stops it and counts it as failed.
	CheckTimeout time.Duration `toml:"check_timeout"`
	// LeadStartTimeout is how long sfy waits for a started lead to run its SessionStart hook before it counts the start as failed.
	LeadStartTimeout time.Duration `toml:"lead_start_timeout"`
	// QueueWaitNote is how long a queued task may wait for a slot before sfy tells the lead. 0 turns the note off.
	QueueWaitNote time.Duration `toml:"queue_wait_note"`
	// NotesMaxLines is the line count of notes.md above which sfy asks the lead to compact it. 0 turns the note off.
	NotesMaxLines int `toml:"notes_max_lines"`
	// ArchiveAfter is how long a done task stays in the task list before sfy archives it. 0 turns it off.
	// A cancelled task also leaves after this time when it is shorter than ArchiveCancelledAfter.
	ArchiveAfter time.Duration `toml:"archive_after"`
	// ArchiveCancelledAfter is how long a cancelled task stays in the task list before sfy archives it. 0 turns it off.
	ArchiveCancelledAfter time.Duration `toml:"archive_cancelled_after"`
	Provider              string        `toml:"provider"`
	Multiplexer           string        `toml:"multiplexer"`
	Models                Models        `toml:"models"`
	Allow                 []string      `toml:"allow"`
	// NoMerge stops the lead from integrating approved branches. The operator merges them by hand.
	// A .sfy.toml file sets it for one repo or for the repos below one folder.
	NoMerge bool `toml:"no_merge"`
	// DraftPR holds the retired draft_pr key, which sfy reads only to warn about it. It is nil when no file sets the key.
	// A later release removes it, so that the key fails the load like any unknown key.
	DraftPR *bool `toml:"draft_pr"`
	// Headless runs the sfy process detached, with its log in sfy.log and no terminal window.
	Headless bool `toml:"headless"`
	// RepoSettings is false when no session of the factory may load the hooks, permissions and tool servers that a repo brings.
	// Nil means true.
	RepoSettings *bool `toml:"repo_settings"`
	// DenyRead and AllowWrite are the sandbox paths for workers and reviewers. An empty list stays empty.
	DenyRead   []string `toml:"deny_read"`
	AllowWrite []string `toml:"allow_write"`
	// PassEnv names the variables that workers and reviewers keep from sfy's own environment.
	PassEnv []string `toml:"pass_env"`
	// AgentPrefix holds the words that go in front of each worker's and reviewer's command. An empty list runs the command as it is.
	AgentPrefix []string `toml:"agent_prefix"`
	// StartHook is the command line that sfy asks before it starts the first worker of a queued task. It is empty without a hook.
	StartHook string `toml:"start_hook"`
	// Multiplexers holds the raw template sets by name. A later package validates and fills them.
	Multiplexers map[string]map[string]string `toml:"multiplexers"`
	// SessionSettings holds one table of provider settings for each session kind. The provider decides what its keys mean.
	SessionSettings map[string]map[string]any `toml:"session_settings"`
	// SessionRules holds one table of permission rules for each session kind. The provider decodes and checks its keys.
	SessionRules map[string]map[string]any `toml:"session_rules"`
	// Wake says which closed sessions sfy resumes when a message arrives for them, and how often.
	Wake Wake `toml:"wake"`
	// setModels holds each models key that a file sets, with its model. It is nil when no file sets one.
	setModels map[string]string
}

// Wake holds the wake setting of each session kind and the cap on wakes of one session.
type Wake struct {
	Lead     bool `toml:"lead"`
	Worker   bool `toml:"worker"`
	Reviewer bool `toml:"reviewer"`
	// MaxPerHour is how many wakes of one session, failed ones included, sfy runs in the last hour.
	MaxPerHour int `toml:"max_per_hour"`
}

// LeavesOutRepoSettings reports whether repo_settings is false.
func (c Config) LeavesOutRepoSettings() bool { return c.RepoSettings != nil && !*c.RepoSettings }

// SessionSettingsError reports a session_settings or session_rules table of a kind that sfy does not know.
type SessionSettingsError struct {
	Kind string
}

func (e *SessionSettingsError) Error() string {
	return fmt.Sprintf("config: unknown session kind %q", e.Kind)
}

// sessionKinds lists the kinds that session_settings and session_rules accept: the lead and each claude agent of the process.
func sessionKinds(p process.Process) []string {
	kinds := []string{"lead"}
	for _, name := range slices.Sorted(maps.Keys(p.Agents)) {
		if p.Agents[name].Role().RunsSession() {
			kinds = append(kinds, name)
		}
	}
	return kinds
}

// validateSessionSettings refuses an unknown kind.
// A key that sfy writes itself, such as permissions, is fine, because the provider merges it with sfy's own value.
func validateSessionSettings(tables map[string]map[string]any, kinds []string) error {
	for _, kind := range slices.Sorted(maps.Keys(tables)) {
		if !slices.Contains(kinds, kind) {
			return &SessionSettingsError{Kind: kind}
		}
	}
	return nil
}

// SettingError reports a setting with a value that sfy cannot use.
type SettingError struct {
	Setting string
	// Unknown is true when sfy does not know the setting, and false when its value is too low.
	Unknown bool
	// Duration is true when the value must be a positive duration.
	Duration bool
	// NonNegative is true when the value must be a duration of 0 or more.
	NonNegative bool
	// NonNegativeCount is true when the value must be a whole number of 0 or more.
	NonNegativeCount bool
	// Command is true when the value must be a list of words that starts with a program, or an empty list.
	Command bool
}

// DefaultQueueWaitNote is the default of queue_wait_note.
const DefaultQueueWaitNote = 10 * time.Minute

// DefaultNotesMaxLines is the default of notes_max_lines.
const DefaultNotesMaxLines = 90

// DefaultArchiveAfter is the default of archive_after.
const DefaultArchiveAfter = 24 * time.Hour

// DefaultArchiveCancelledAfter is the default of archive_cancelled_after.
const DefaultArchiveCancelledAfter = time.Hour

// DefaultNoteFallbackAfter is the default of note_fallback_after.
// It covers a long tool call, because the hook delivers a note only between tool calls or at the end of the turn.
const DefaultNoteFallbackAfter = 5 * time.Minute

// DefaultCheckTimeout is the default of check_timeout.
const DefaultCheckTimeout = 20 * time.Minute

// DefaultLeadStartTimeout is the default of lead_start_timeout.
const DefaultLeadStartTimeout = 90 * time.Second

func (e *SettingError) Error() string {
	if e.Unknown {
		return fmt.Sprintf("config: unknown setting %s", e.Setting)
	}
	if e.NonNegative {
		return fmt.Sprintf("config: %s must be a duration of 0 or more, such as 10m", e.Setting)
	}
	if e.NonNegativeCount {
		return fmt.Sprintf("config: %s must be 0 or more", e.Setting)
	}
	if e.Command {
		return fmt.Sprintf("config: %s must start with a program, or be an empty list", e.Setting)
	}
	if e.Duration {
		return fmt.Sprintf("config: %s must be a positive duration, such as 5m", e.Setting)
	}
	return fmt.Sprintf("config: %s must be 1 or more", e.Setting)
}

func defaults(userTempDir func() (string, error)) Config {
	return Config{
		RepoSettings:          new(true),
		ReviewRounds:          3,
		MaxWorkers:            2,
		MaxWorkersMachine:     6,
		ResendMinutes:         5,
		QuickList:             true,
		NoteFallbackAfter:     DefaultNoteFallbackAfter,
		CheckTimeout:          DefaultCheckTimeout,
		LeadStartTimeout:      DefaultLeadStartTimeout,
		QueueWaitNote:         DefaultQueueWaitNote,
		NotesMaxLines:         DefaultNotesMaxLines,
		ArchiveAfter:          DefaultArchiveAfter,
		ArchiveCancelledAfter: DefaultArchiveCancelledAfter,
		Provider:              "claude",
		Multiplexer:           "tmux",
		Models:                Models{Lead: "opus", Worker: "sonnet", Reviewer: "sonnet"},
		Allow:                 []string{"git", "make", "go", "gofmt"},
		DenyRead: []string{
			"~/.ssh", "~/.aws", "~/.gnupg",
			"~/.netrc", "~/.docker", "~/.kube", "~/.config/gh", "~/.claude.json",
		},
		AllowWrite: defaultAllowWrite(runtime.GOOS, userTempDir),
		Wake:       Wake{Worker: true, Reviewer: true, MaxPerHour: 3},
	}
}

// getconfTempDir looks up the macOS per-user temp folder.
func getconfTempDir() (string, error) {
	out, err := exec.CommandContext(context.Background(), "getconf", "DARWIN_USER_TEMP_DIR").Output()
	return string(out), err
}

// defaultAllowWrite lists the default sandbox write paths for an operating system.
// On macOS, mktemp and other tools write to the per-user temp folder, not to TMPDIR.
func defaultAllowWrite(goos string, userTempDir func() (string, error)) []string {
	paths := []string{cacheDir(goos), "~/go/pkg/mod"}
	if goos != "darwin" {
		return paths
	}
	dir, err := userTempDir()
	dir = strings.TrimRight(strings.TrimSpace(dir), "/")
	if err != nil || dir == "" {
		return paths
	}
	return append(paths, dir)
}

// cacheDir returns the user cache folder for an operating system, with ~ for the home folder.
func cacheDir(goos string) string {
	if goos == "darwin" {
		return "~/Library/Caches"
	}
	return "~/.cache"
}

// Load reads <home>/config.toml. A missing file gives the defaults, and a setting left out keeps its default.
func Load(home string) (Config, error) {
	return load(getconfTempDir, filepath.Join(home, "config.toml"))
}

// configFiles returns the config files of each layer, lowest first: the .toml files of config.d in name order, then config.toml.
func configFiles(home, userHome string) ([]string, error) {
	layers, err := Layers(home, userHome)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, dir := range layers {
		files, err := layerConfigFiles(dir)
		if err != nil {
			return nil, err
		}
		paths = append(paths, files...)
	}
	return paths, nil
}

// layerConfigFiles returns the config files of one layer folder in the order that sfy reads them. config.toml may be missing.
func layerConfigFiles(dir string) ([]string, error) {
	parts, err := configParts(filepath.Join(dir, "config.d"))
	if err != nil {
		return nil, err
	}
	return append(parts, filepath.Join(dir, "config.toml")), nil
}

// configParts returns the .toml files of the folder dir in name order, with links followed.
// A missing folder gives none, and a file without .toml or a folder is skipped.
func configParts(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	var paths []string
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ".toml" {
			continue
		}
		path := filepath.Join(dir, e.Name())
		info, err := os.Stat(path)
		if err != nil {
			return nil, &FileError{Path: path, Err: err}
		}
		if !info.IsDir() {
			paths = append(paths, path)
		}
	}
	return paths, nil
}

// LoadFactory merges the config files of each folder from Layers onto the defaults, as configFiles orders them.
// Any file may be missing. A setting that a later file leaves out keeps the value of an earlier file.
func LoadFactory(home, userHome string) (Config, error) {
	paths, err := configFiles(home, userHome)
	if err != nil {
		return Config{}, err
	}
	return load(getconfTempDir, paths...)
}

// LoadProcess returns the settings of LoadFactory and the factory's task process, which the agents, lists and start keys change.
func LoadProcess(home, userHome string) (Config, process.Process, error) {
	paths, err := configFiles(home, userHome)
	if err != nil {
		return Config{}, process.Process{}, err
	}
	return loadWithProcess(getconfTempDir, paths...)
}

// load is loadWithProcess for a caller that needs only the settings.
func load(userTempDir func() (string, error), paths ...string) (Config, error) {
	c, _, err := loadWithProcess(userTempDir, paths...)
	return c, err
}

// loadWithProcess merges the files with mergeTables, decodes the result onto the defaults once, and then checks the values once.
func loadWithProcess(userTempDir func() (string, error), paths ...string) (Config, process.Process, error) {
	var none process.Process
	merged := rawTable{}
	for _, path := range paths {
		raw, err := readTable(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return Config{}, none, err
		}
		merged = mergeTables(merged, raw)
	}
	merged, setModels := splitAgentModels(merged)
	// MachineWith alone reads this key, and only from the config.toml of ~/.sfy.
	delete(merged, withKey)
	c := defaults(userTempDir)
	var text strings.Builder
	if err := toml.NewEncoder(&text).Encode(merged); err != nil {
		return Config{}, none, fmt.Errorf("config: %w", err)
	}
	md, err := toml.Decode(text.String(), &c)
	if err != nil {
		return Config{}, none, fmt.Errorf("config: %w", err)
	}
	if key, ok := firstUnknown(md); ok {
		return Config{}, none, &SettingError{Setting: key, Unknown: true}
	}
	if err := checkValues(c); err != nil {
		return Config{}, none, err
	}
	p, err := process.Parse(c.Provider, process.SessionHarnesses(), text.String())
	if err != nil {
		return Config{}, none, err
	}
	if err := p.Validate(nil); err != nil {
		return Config{}, none, err
	}
	kinds := sessionKinds(p)
	for _, tables := range []map[string]map[string]any{c.SessionSettings, c.SessionRules} {
		if err := validateSessionSettings(tables, kinds); err != nil {
			return Config{}, none, err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(setModels)) {
		if !fixedModelKey(name) && !slices.Contains(kinds, name) {
			return Config{}, none, &SettingError{Setting: "models." + name, Unknown: true}
		}
	}
	c.setModels = setModels
	return c, p, nil
}

// fixedModelKey reports whether the models key name is a field of Models.
func fixedModelKey(name string) bool { return name == "lead" || name == "worker" || name == "reviewer" }

// splitAgentModels takes each models key that names another agent than the lead, the worker and the reviewer out of the merged table.
// Such a key holds the model of the session agent of its name. The models table keeps the three fixed keys.
// It also returns the model of each key that the table sets.
func splitAgentModels(merged rawTable) (rawTable, map[string]string) {
	models, ok := merged["models"].(map[string]any)
	if !ok {
		return merged, nil
	}
	set := map[string]string{}
	kept := map[string]any{}
	for k, v := range models {
		model, isText := v.(string)
		if isText {
			set[k] = model
		}
		if fixedModelKey(k) || !isText {
			kept[k] = v
		}
	}
	out := maps.Clone(merged)
	out["models"] = kept
	return out, set
}

// ModelOf returns the model of the named session agent on harness: its models key, when a file sets one.
// Without one, a claude verdict agent gets the reviewer's model, and every other claude agent the worker's model.
// An agent of another harness gets no model then.
func (c Config) ModelOf(agent, harness string, verdict bool) string {
	switch {
	case c.setModels[agent] != "":
		return c.setModels[agent]
	case harness != process.Claude:
		return ""
	case agent == "reviewer" || (verdict && agent != "worker"):
		return c.Models.Reviewer
	}
	return c.Models.Worker
}

// checkValues refuses an agent_prefix without a program, and a number or a duration that is too low.
func checkValues(c Config) error {
	if len(c.AgentPrefix) > 0 && c.AgentPrefix[0] == "" {
		return &SettingError{Setting: "agent_prefix", Command: true}
	}
	if c.NotesMaxLines < 0 {
		return &SettingError{Setting: "notes_max_lines", NonNegativeCount: true}
	}
	if c.ArchiveAfter < 0 {
		return &SettingError{Setting: "archive_after", NonNegative: true}
	}
	if c.ArchiveCancelledAfter < 0 {
		return &SettingError{Setting: "archive_cancelled_after", NonNegative: true}
	}
	return checkNumbers(c)
}

// checkNumbers refuses a number or a duration that is too low.
func checkNumbers(c Config) error {
	switch {
	case c.ReviewRounds < 1:
		return &SettingError{Setting: "review_rounds"}
	case c.MaxWorkers < 1:
		return &SettingError{Setting: "max_workers"}
	case c.MaxWorkersMachine < 1:
		return &SettingError{Setting: "max_workers_machine"}
	case c.ResendMinutes < 1:
		return &SettingError{Setting: "resend_minutes"}
	case c.NoteFallbackAfter <= 0:
		return &SettingError{Setting: "note_fallback_after", Duration: true}
	case c.CheckTimeout <= 0:
		return &SettingError{Setting: "check_timeout", Duration: true}
	case c.LeadStartTimeout <= 0:
		return &SettingError{Setting: "lead_start_timeout", Duration: true}
	case c.QueueWaitNote < 0:
		return &SettingError{Setting: "queue_wait_note", NonNegative: true}
	case c.Wake.MaxPerHour < 1:
		return &SettingError{Setting: "wake.max_per_hour"}
	}
	return nil
}

// firstUnknown returns the first key that no field took.
// It skips the parts inside a session_settings or session_rules value, because those belong to the provider.
func firstUnknown(md toml.MetaData) (string, bool) {
	for _, key := range md.Undecoded() {
		if len(key) > 3 && (key[0] == "session_settings" || key[0] == "session_rules") {
			continue
		}
		// The process package decodes and checks these keys itself.
		if key[0] == "agents" || key[0] == "lists" || key[0] == "start" {
			continue
		}
		return key.String(), true
	}
	return "", false
}

// NamePrefixEnv is the variable that scopes the factory lookup by a name prefix.
const NamePrefixEnv = "SFY_NAME_PREFIX"

// maxNamePrefix is the longest name prefix, so a factory name keeps room for the working folder's name.
const maxNamePrefix = 16

// namePrefixForm matches a non-empty name prefix: lowercase letters, digits and -, ending in -.
var namePrefixForm = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*-$`)

// NamePrefix returns the name prefix of the environment, or an empty string when SFY_NAME_PREFIX is unset or empty.
// A value that is too long or has other characters than lowercase letters, digits and -, or does not end in -, fails and names the variable.
func NamePrefix(env func(string) string) (string, error) {
	prefix := env(NamePrefixEnv)
	if prefix == "" {
		return "", nil
	}
	if len(prefix) > maxNamePrefix || !namePrefixForm.MatchString(prefix) {
		return "", &NamePrefixError{Value: prefix}
	}
	return prefix, nil
}

// NamePrefixError reports a SFY_NAME_PREFIX value of the wrong form.
type NamePrefixError struct{ Value string }

func (e *NamePrefixError) Error() string {
	return fmt.Sprintf("%s must hold lowercase letters, digits and -, end in -, and have at most %d characters, but it is %q", NamePrefixEnv, maxNamePrefix, e.Value)
}

// Lookup returns the factory folder of the environment.
// SFY_HOME wins. With a name prefix in SFY_NAME_PREFIX, FindFactory chooses, and where it finds none, the lookup fails.
// Without a name prefix, PickFactory chooses, and where it finds none, the default factory folder wins.
func Lookup(env func(string) string) (string, error) {
	if h := env("SFY_HOME"); h != "" {
		return h, nil
	}
	prefix, err := NamePrefix(env)
	if err != nil {
		return "", err
	}
	cwd, cwdErr := os.Getwd()
	if prefix != "" {
		if cwdErr == nil {
			if state, ok := FindFactory(env("HOME"), cwd, prefix); ok {
				return state, nil
			}
		}
		return "", &NoFactoryError{Prefix: prefix}
	}
	if cwdErr == nil {
		if state, err := PickFactory(env("HOME"), cwd); state != "" || err != nil {
			return state, err
		}
	}
	return DefaultHome(env("HOME")), nil
}

// NoFactoryError reports a lookup with a name prefix that finds no factory folder with that name prefix.
type NoFactoryError struct{ Prefix string }

func (e *NoFactoryError) Error() string {
	return fmt.Sprintf("no factory with the name prefix %s here", e.Prefix)
}

// Home returns the factory folder that Lookup finds. A caller that must report a failed lookup runs Lookup first.
// When Lookup fails, Home returns the default factory folder.
func Home(env func(string) string) string {
	home, err := Lookup(env)
	if err != nil {
		return DefaultHome(env("HOME"))
	}
	return home
}

// Prefix returns the text that goes in front of every terminal session name and worker branch of a factory folder.
// The default folder, .sfy in the user's home folder, has an empty prefix.
// Any other folder gets its base name without a leading dot, in lower case, with each character outside a-z0-9- replaced by -, and a final -.
func Prefix(home string, env func(string) string) string {
	home = filepath.Clean(home)
	if home == filepath.Join(env("HOME"), ".sfy") {
		return ""
	}
	name := strings.ToLower(strings.TrimPrefix(filepath.Base(home), "."))
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}
		return '-'
	}, name) + "-"
}
