package claude

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/process"
)

// The keys of a session_rules table. Each holds a list of strings.
const (
	allowKey            = "allow"
	excludedCommandsKey = "excluded_commands"
)

// CheckConfig refuses a session_rules table with an unknown key or with a value that is not a list of strings.
// It also refuses a permission rule whose {factory} placeholder cannot stand for the factory folder home.
// Both errors are a config.FileError for the file that set the value. The map sources is the one config.Sources returns.
func CheckConfig(cfg config.Config, proc process.Process, home string, sources map[string]string) error {
	for _, kind := range slices.Sorted(maps.Keys(cfg.SessionRules)) {
		table := cfg.SessionRules[kind]
		for _, key := range slices.Sorted(maps.Keys(table)) {
			path := toml.Key{"session_rules", kind, key}.String()
			if key != allowKey && key != excludedCommandsKey {
				return &config.SettingError{Setting: path, Unknown: true}
			}
			if _, ok := stringList(table[key]); !ok {
				_, isTable := table[key].(map[string]any)
				return &config.FileError{Path: sourceOf(sources, path, isTable), Err: fmt.Errorf("%s must be a list of strings", path)}
			}
		}
	}
	return checkPlaceholders(cfg, proc, home, sources)
}

// checkPlaceholders runs expandRule on each permission rule of the config, so a bad one fails before a session starts.
func checkPlaceholders(cfg config.Config, proc process.Process, home string, sources map[string]string) error {
	lists := map[string][]string{}
	add := func(list []string, key ...string) { lists[toml.Key(key).String()] = list }
	for kind, table := range cfg.SessionRules {
		list, _ := stringList(table[allowKey])
		add(list, "session_rules", kind, allowKey)
	}
	for kind, table := range cfg.SessionSettings {
		permissions, _ := table["permissions"].(map[string]any)
		for _, key := range []string{"allow", "deny"} {
			// A value of another shape holds no rule that sfy expands.
			list, _ := stringList(permissions[key])
			add(list, "session_settings", kind, "permissions", key)
		}
	}
	for name, a := range proc.Agents {
		add(a.Permissions.Allow, "agents", name, "permissions", allowKey)
	}
	for _, key := range slices.Sorted(maps.Keys(lists)) {
		// An agent with like has a copy of another agent's list and no file of its own.
		file, ok := sources[key]
		if !ok {
			continue
		}
		if _, err := expandRules(lists[key], home); err != nil {
			return &config.FileError{Path: file, Err: fmt.Errorf("%s: %w", key, err)}
		}
	}
	return nil
}

// CONTRACT: toml.Decode gives each value of a session_rules table as any, so v is any.
// stringList returns v as a list of strings, and false when v is not one. A nil v gives false.
func stringList(v any) ([]string, bool) {
	items, ok := v.([]any)
	if !ok {
		return nil, false
	}
	list := make([]string, 0, len(items))
	for _, item := range items {
		s, ok := item.(string)
		if !ok {
			return nil, false
		}
		list = append(list, s)
	}
	return list, true
}

// sourceOf returns the file that set the value at the key path.
// A table has no source of its own, so its file is the one of the first key path below it, unless the table is empty.
func sourceOf(sources map[string]string, path string, isTable bool) string {
	if isTable {
		for _, key := range slices.Sorted(maps.Keys(sources)) {
			if strings.HasPrefix(key, path+".") {
				return sources[key]
			}
		}
	}
	return sources[path]
}

// rules returns the list at key of the session_rules table named table, or none when the table lacks it.
// CheckConfig has already refused any other value.
func (a adapter) rules(table, key string) []string {
	list, _ := stringList(a.cfg.SessionRules[table][key])
	return list
}
