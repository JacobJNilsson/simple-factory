package codex

import (
	"fmt"
	"maps"
	"slices"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/process"
)

// ClaudeTableError reports a table of Claude Code settings for an agent that runs on Codex.
type ClaudeTableError struct{ Table, Agent string }

func (e *ClaudeTableError) Error() string {
	return fmt.Sprintf("config: %s.%s holds Claude Code settings, and the agent %s runs on codex. Remove the table, or set the agent's harness to claude.", e.Table, e.Agent, e.Agent)
}

// CheckConfig refuses a session_rules or session_settings table of an agent that runs on Codex, because Codex reads neither.
func CheckConfig(cfg config.Config, proc process.Process, _ string, _ map[string]string) error {
	for _, t := range []struct {
		name   string
		agents map[string]map[string]any
	}{{"session_rules", cfg.SessionRules}, {"session_settings", cfg.SessionSettings}} {
		for _, agent := range slices.Sorted(maps.Keys(t.agents)) {
			if proc.Agents[agent].Harness == process.Codex {
				return &ClaudeTableError{Table: t.name, Agent: agent}
			}
		}
	}
	return nil
}
