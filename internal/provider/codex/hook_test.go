package codex_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/provider/codex"
)

func TestASessionTrustsItsOwnHooksAlone(t *testing.T) {
	base, adapter := machine(t)

	cmd, err := adapter.Command(repoTask(base, "worker"))
	if err != nil {
		t.Fatalf("Command: %s", err)
	}
	hooks := written(t, cmd.Argv).Hooks

	// Each hash is the SHA-256 of the hook's compact JSON with sorted keys, as sha256sum computes it.
	// The JSON has the form {"event_name":"stop","hooks":[{"async":false,"command":"...","timeout":10,"type":"command"}]}.
	const key = "/<session-flags>/config.toml:"
	wantState := map[string]map[string]string{
		key + "session_start:0:0":      {"trusted_hash": "sha256:7a4d88e94f2af4887b73452f90fed5d98a8ae9e1de6fe640f847e1c1fbc5fa07"},
		key + "user_prompt_submit:0:0": {"trusted_hash": "sha256:ba9da22e25206807f387e3e3ee6e5797b23f75f62b54d1344f378974b91db597"},
		key + "pre_tool_use:0:0":       {"trusted_hash": "sha256:74678cc31e2081e1368aa13a05f7e2884fa4af7ecf8f41c35256c54259f2e223"},
		key + "stop:0:0":               {"trusted_hash": "sha256:48208a680ffedd9fb3610e03f3d92f7ae7d96ce834b9952388b24de8e937b2e6"},
		key + "permission_request:0:0": {"trusted_hash": "sha256:7d7245fa75e2374b36cfb5521bec29b18c3df76b7e03417722c069c1832a234a"},
	}
	if !reflect.DeepEqual(wantState, hooks.State) {
		t.Errorf("state %v, want %v", hooks.State, wantState)
	}
}

// Codex runs a hook with a shell outside its sandbox, so the hook reaches the sfy socket.
func TestEachHookReportsItsEventWithoutTheReportSocket(t *testing.T) {
	base, _ := machine(t)
	// The fake sfy prints its words and the report socket that it got.
	bin := filepath.Join(t.TempDir(), "s f'y")
	err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"$* ${SFY_REPORT_SOCKET-unset}\"\n"), 0o700)
	if err != nil {
		t.Fatalf("WriteFile: %s", err)
	}
	adapter := codex.New(config.Config{}, filepath.Join(base, "home/.sfy/factories/web"), bin)
	cmd, err := adapter.Command(repoTask(base, "worker"))
	if err != nil {
		t.Fatalf("Command: %s", err)
	}

	got := map[string]string{}
	hooks := written(t, cmd.Argv).Hooks
	for event, groups := range map[string]hookGroups{
		"SessionStart": hooks.SessionStart, "UserPromptSubmit": hooks.UserPromptSubmit, "PreToolUse": hooks.PreToolUse,
		"Stop": hooks.Stop, "PermissionRequest": hooks.PermissionRequest,
	} {
		sh := exec.CommandContext(t.Context(), "sh", "-c", groups[0].Hooks[0].Command)
		sh.Env = append(os.Environ(), "SFY_REPORT_SOCKET=/s.sock")
		out, err := sh.Output()
		if err != nil {
			t.Fatalf("sh: %s", err)
		}
		got[event] = strings.TrimSpace(string(out))
	}

	want := map[string]string{
		"SessionStart":      "hook session-start unset",
		"UserPromptSubmit":  "hook busy unset",
		"PreToolUse":        "hook working unset",
		"Stop":              "hook turn-ended unset",
		"PermissionRequest": "hook permission unset",
	}
	if !reflect.DeepEqual(want, got) {
		t.Errorf("hooks printed %v, want %v", got, want)
	}
}

// Nobody answers a prompt in a worker pane, so a request is denied also when sfy cannot answer.
func TestThePermissionHookDeniesWhenSfyFails(t *testing.T) {
	base, adapter := machine(t)
	cmd, err := adapter.Command(repoTask(base, "worker"))
	if err != nil {
		t.Fatalf("Command: %s", err)
	}
	// The fixture's sfy binary does not exist.
	hook := written(t, cmd.Argv).Hooks.PermissionRequest[0].Hooks[0]

	out, err := exec.CommandContext(t.Context(), "sh", "-c", hook.Command).Output()
	if err != nil {
		t.Fatalf("sh: %s", err)
	}

	var reply struct {
		HookSpecificOutput struct {
			HookEventName string
			Decision      struct{ Behavior string }
		}
	}
	if err := json.Unmarshal(out, &reply); err != nil {
		t.Fatalf("Unmarshal %s: %s", out, err)
	}
	got := reply.HookSpecificOutput
	if got.HookEventName != "PermissionRequest" || got.Decision.Behavior != "deny" {
		t.Errorf("reply %s, want a denial", out)
	}
}
