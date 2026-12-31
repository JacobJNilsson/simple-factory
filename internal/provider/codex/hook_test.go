package codex_test

import (
	"encoding/json"
	"os/exec"
	"reflect"
	"testing"
)

func TestThePermissionHookDeniesAndHoldsItsOwnTrust(t *testing.T) {
	base, adapter := machine(t)

	cmd, err := adapter.Command(repoTask(base, "worker"))
	if err != nil {
		t.Fatalf("Command: %s", err)
	}
	hooks := written(t, cmd.Argv).Hooks
	hook := hooks.PermissionRequest[0].Hooks[0]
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
	if got.HookEventName != "PermissionRequest" || got.Decision.Behavior != "deny" || hook.Timeout != 10 {
		t.Errorf("reply %s, timeout %d, want a denial and 10", out, hook.Timeout)
	}
	// The hash is the SHA-256 of the hook's compact JSON with sorted keys, as sha256sum computes it.
	wantState := map[string]map[string]string{"/<session-flags>/config.toml:permission_request:0:0": {
		"trusted_hash": "sha256:bb9c35eb1c0fc9d031f9305959811dbd806ed9bf83d74a258d396bed1f7f60b0",
	}}
	if !reflect.DeepEqual(wantState, hooks.State) {
		t.Errorf("state %v, want %v", hooks.State, wantState)
	}
}
