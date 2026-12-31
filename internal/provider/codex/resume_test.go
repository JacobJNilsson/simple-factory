package codex_test

import (
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/provider/claude/hookcmd"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

// startHook runs the SessionStart hook of the session worker-t1 of the factory web, with the input that Codex gives it.
func startHook(t *testing.T, base, id string) {
	t.Helper()
	env := map[string]string{"SFY_HOME": base + "/home/.sfy/factories/web", "SFY_AGENT": "worker-t1"}
	input := `{"session_id":"` + id + `","hook_event_name":"SessionStart","source":"startup"}`
	getenv := func(key string) string { return env[key] }
	code, err := hookcmd.Run([]string{"session-start"}, getenv, strings.NewReader(input), io.Discard, io.Discard,
		func() protocol.Caller { return protocol.Caller{} }, nil)
	if err != nil || code != 0 {
		t.Fatalf("Run: code %d, %v", code, err)
	}
}

func TestAResumeContinuesTheConversationThatTheStartHookRecorded(t *testing.T) {
	base, adapter := machine(t)
	s := repoTask(base, "worker")
	const id = "019a1b2c-3d4e-7f50-8a9b-0c1d2e3f4a5b"
	_, err := adapter.Command(s)
	if err != nil {
		t.Fatalf("Command: %s", err)
	}
	startHook(t, base, id)
	started := adapter.Ready("worker-t1")
	s.Spec.Resume, s.Spec.ResumePrompt = true, "Fix the test."

	resumes := adapter.Resumes(s.Spec)
	cmd, err := adapter.Command(s)
	if err != nil {
		t.Fatalf("Command: %s", err)
	}
	ready := adapter.Ready("worker-t1")

	ends := slices.Concat(cmd.Argv[:5], cmd.Argv[len(cmd.Argv)-2:])
	want := []string{"codex", "resume", id, "-m", "gpt", "--", "Fix the test."}
	if !slices.Equal(ends, want) {
		t.Errorf("first and last words %q, want %q", ends, want)
	}
	// A new start has to prove itself again.
	if !started || !resumes || ready {
		t.Errorf("ready after the hook %v, resumes %v, ready after the new command %v", started, resumes, ready)
	}
}

func TestANewStartForgetsTheEarlierConversation(t *testing.T) {
	base, adapter := machine(t)
	s := repoTask(base, "worker")
	startHook(t, base, "019a1b2c-3d4e-7f50-8a9b-0c1d2e3f4a5b")

	_, err := adapter.Command(s)
	if err != nil {
		t.Fatalf("Command: %s", err)
	}
	resume := session.Spec{Name: "worker-t1", Kind: "worker", Resume: true}
	resumes := adapter.Resumes(resume)

	if resumes {
		t.Error("the session resumes a conversation of an earlier start")
	}
}
