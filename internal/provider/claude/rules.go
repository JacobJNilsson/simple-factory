package claude

import (
	_ "embed"
	"strings"
)

//go:embed shell-commands.md
var shellCommands string

const (
	readTool     = "the Read tool"
	backtickRule = "- Never put a backtick (`` ` ``) in the text of an sfy command, not even inside quotes. The call then stays in the sandbox and fails. Write a code name in plain text or in quotes."
	// delivery follows "notes and messages", because sfy delivers both through Claude Code's hooks.
	delivery = " as hook feedback"
)

// Rules returns the text of each slot in the built-in prompt of kind, keyed by slot name.
// It returns nil for a prompt with no slots.
func (adapter) Rules(kind string) map[string]string {
	shell := strings.TrimRight(shellCommands, "\n")
	switch kind {
	case "worker":
		return map[string]string{"read-tool": readTool, "edit-tools": "the Edit and Write tools", "backtick-rule": backtickRule, "delivery": delivery, "shell-commands": shell}
	case "reviewer":
		return map[string]string{"read-tool": readTool, "backtick-rule": backtickRule, "delivery": delivery, "shell-commands": shell}
	case "lead":
		return map[string]string{"delivery": delivery}
	case "lead-memory":
		return map[string]string{"read-tool": readTool, "search-tools": "the Read, Glob and Grep tools"}
	}
	return nil
}
