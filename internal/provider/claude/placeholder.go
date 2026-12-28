package claude

import (
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// factoryPlaceholder stands for the factory folder at the start of the path of a Read or Edit rule.
const factoryPlaceholder = "{factory}"

var (
	// fileRule matches a rule whose text is a path, and captures the tool and the path.
	fileRule = regexp.MustCompile(`(?s)^(Read|Edit)\((.*)\)$`)
	// leadingPlaceholder matches a placeholder that is the first part of a path, and captures its name.
	leadingPlaceholder = regexp.MustCompile(`^\{([a-z_]+)\}(/|$)`)
)

// expandRule returns rule with {factory} replaced by the absolute path of the factory folder home.
// It refuses another placeholder at the start of a path, {factory} anywhere else, and a result that could reach outside the folder.
func expandRule(rule, home string) (string, error) {
	var tool, path string
	if m := fileRule.FindStringSubmatch(rule); m != nil {
		tool, path = m[1], m[2]
	}
	if m := leadingPlaceholder.FindStringSubmatch(path); m != nil && "{"+m[1]+"}" != factoryPlaceholder {
		return "", fmt.Errorf("the rule %s has the unknown placeholder {%s}", rule, m[1])
	}
	if !strings.Contains(rule, factoryPlaceholder) {
		return rule, nil
	}
	rest, atStart := strings.CutPrefix(path, factoryPlaceholder)
	if !atStart || !strings.HasPrefix(rest, "/") || strings.Contains(rest, factoryPlaceholder) {
		return "", fmt.Errorf("the rule %s may hold %s only at the start of the path of a Read or Edit rule, followed by /", rule, factoryPlaceholder)
	}
	if slices.Contains(strings.Split(rest, "/"), "..") {
		return "", fmt.Errorf(`the rule %s may hold no ".." after %s`, rule, factoryPlaceholder)
	}
	dir, err := filepath.Abs(home)
	if err != nil {
		return "", err
	}
	// A rule is a gitignore pattern inside parentheses, so these characters could make it match other files.
	if strings.ContainsAny(dir, "*?[]{}()\\\n") {
		return "", fmt.Errorf("the rule %s cannot name the factory folder %s, because its path has a character with a meaning in rules", rule, dir)
	}
	return tool + "(" + rulePath(dir) + rest + ")", nil
}

func expandRules(rules []string, home string) ([]string, error) {
	out := make([]string, len(rules))
	for i, rule := range rules {
		var err error
		if out[i], err = expandRule(rule, home); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// expandSettings returns a copy of a session_settings table with the placeholders of its permission rules replaced.
// It leaves a list entry that is no string as it is.
func expandSettings(table values, home string) (values, error) {
	permissions, ok := table["permissions"].(map[string]any)
	if !ok {
		return table, nil
	}
	permissions = maps.Clone(permissions)
	for _, key := range []string{"allow", "deny"} {
		list, ok := permissions[key].([]any)
		if !ok {
			continue
		}
		list = slices.Clone(list)
		for i, item := range list {
			rule, ok := item.(string)
			if !ok {
				continue
			}
			expanded, err := expandRule(rule, home)
			if err != nil {
				return nil, err
			}
			list[i] = expanded
		}
		permissions[key] = list
	}
	table = maps.Clone(table)
	table["permissions"] = permissions
	return table, nil
}
