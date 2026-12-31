package codex

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

const (
	// denial is the PermissionRequest hook output that denies the request. It holds no single quote, so echo takes it in quotes.
	denial = `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"deny","message":"Nobody answers a permission prompt in this session."}}}`
	// hookTimeout is in seconds. It is part of the hook's trust hash.
	hookTimeout = 10
)

// hooks returns the hooks table of a session, with the trust of each hook, so Codex runs it without a review by a person.
// The trust is the SHA-256 of the hook as compact JSON with sorted keys. It covers these hooks alone.
func (a adapter) hooks() table {
	out, state := table{}, table{}
	for _, h := range []struct{ event, label, command string }{
		{"SessionStart", "session_start", a.sfyHook("session-start")},
		{"UserPromptSubmit", "user_prompt_submit", a.sfyHook("busy")},
		{"PreToolUse", "pre_tool_use", a.sfyHook("working")},
		{"Stop", "stop", a.sfyHook("turn-ended")},
		// A request is denied also when sfy cannot answer.
		{"PermissionRequest", "permission_request", a.sfyHook("permission") + " || echo '" + denial + "'"},
	} {
		handler := table{"type": "command", "command": h.command, "timeout": hookTimeout}
		out[h.event] = []any{table{"hooks": []any{handler}}}
		identity := jsonText(table{
			"event_name": h.label,
			"hooks":      []any{table{"type": "command", "command": h.command, "timeout": hookTimeout, "async": false}},
		})
		// Codex names a hook of the -c flags by its event, its group and its place in the group.
		state["/<session-flags>/config.toml:"+h.label+":0:0"] = table{"trusted_hash": fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(identity)))}
	}
	out["state"] = state
	return out
}

// sfyHook returns the shell command of the hook that runs "sfy hook event".
// The report socket takes no hook event, and a hook runs outside Codex's sandbox, so the command uses the sfy socket.
func (a adapter) sfyHook(event string) string {
	bin := "'" + strings.ReplaceAll(a.bin, "'", `'\''`) + "'"
	return "env -u " + protocol.ReportSocketEnv + " " + bin + " hook " + event
}
