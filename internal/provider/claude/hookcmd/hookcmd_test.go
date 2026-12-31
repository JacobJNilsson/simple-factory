package hookcmd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/identity"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/provider/claude"
	"github.com/JacobJNilsson/simple-factory/internal/registration"
	"github.com/JacobJNilsson/simple-factory/internal/server"
	"github.com/JacobJNilsson/simple-factory/internal/store"
)

func noteHookRun(env func(string) string, event string) (code int, out, errb string) {
	return noteHookRunWith(env, event, "{}")
}

func noteHookRunWith(env func(string) string, event, stdin string) (code int, out, errb string) {
	return runWith(env, []string{event}, stdin)
}

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

// runWith runs the hook command that args name, with a sender that calls the socket of the factory folder and prints the reply.
func runWith(env func(string) string, args []string, stdin string) (code int, out, errb string) {
	var o, e bytes.Buffer
	caller := func() protocol.Caller { return protocol.Caller{Agent: env("SFY_AGENT")} }
	send := func(_ string, req protocol.Request, reply func(string) string) int {
		ans, err := server.Call(filepath.Join(env("SFY_HOME"), "sfy.sock"), req)
		if err != nil {
			return exitFailed
		}
		if text := reply(strings.TrimRight(ans.Text, "\n")); text != "" {
			_, _ = fmt.Fprintln(&o, text)
		}
		return exitOK
	}
	code, err := Run(args, env, strings.NewReader(stdin), &o, &e, caller, send)
	if err != nil {
		_, _ = fmt.Fprint(&e, err)
	}
	return code, o.String(), e.String()
}

func noteEnv(t *testing.T, agent string) (func(string) string, string) {
	t.Helper()
	home := t.TempDir()
	path, _ := claude.NotePath(home, "worker-t1")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	return envOf(map[string]string{"SFY_HOME": home, "SFY_AGENT": agent}), path
}

func TestNoteHookOfALeadWithTheOldNameReadsTheNoteOfTheLead(t *testing.T) {
	home := t.TempDir()
	path, _ := claude.NotePath(home, "lead")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := claude.AppendNote(path, "", "From operator:\nhi"); err != nil {
		t.Fatal(err)
	}

	code, _, errb := noteHookRun(envOf(map[string]string{"SFY_HOME": home, "SFY_AGENT": "main"}), "note")

	if code != 2 || errb != "From operator:\nhi\n" {
		t.Fatalf("code %d, stderr %q", code, errb)
	}
}

func TestNoteHookPrintsTheNotesToStderrAndExitsWithTwo(t *testing.T) {
	env, path := noteEnv(t, "worker-t1")
	if err := claude.AppendNote(path, "", "From main:\nPlease rebase."); err != nil {
		t.Fatal(err)
	}

	code, out, errb := noteHookRun(env, "note")

	if code != 2 || out != "" || errb != "From main:\nPlease rebase.\n" {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errb)
	}
	if fi, err := os.Stat(path); err != nil || fi.Size() != 0 {
		t.Fatalf("the note file is not empty and in place: %v", err)
	}
}

// storeMessage puts the unread message m1 for worker-t1 into the factory folder that the hook env names.
func storeMessage(t *testing.T, env func(string) string) store.Store {
	t.Helper()
	st := store.Files(env("SFY_HOME"))
	if err := st.Send(store.Message{ID: "m1", From: "lead", To: "worker-t1", Body: "Please rebase.", Created: time.Now()}); err != nil {
		t.Fatal(err)
	}
	return st
}

// No socket answers here, so sfy never hears of the take.
func TestATakeWhileSfyIsDownLeavesTheMessageUnread(t *testing.T) {
	env, path := noteEnv(t, "worker-t1")
	st := storeMessage(t, env)
	err := claude.AppendNote(path, "m1", "From main:\nPlease rebase.")
	if err != nil {
		t.Fatalf("AppendNote: %s", err)
	}

	code, _, errb := noteHookRun(env, "note")

	if code != 2 || errb != "From main:\nPlease rebase.\n" {
		t.Fatalf("code %d, stderr %q", code, errb)
	}
	unread, err := st.Unread("worker-t1")
	if err != nil {
		t.Fatalf("Unread: %s", err)
	}
	if len(unread) != 1 {
		t.Fatalf("unread after the drain: %+v", unread)
	}
}

// The hook reads the store while the note file still holds the text, so sfy cannot count the send before the hook decided what to print.
func TestAHookThatCannotReadTheStoreLeavesTheNoteInTheFile(t *testing.T) {
	env, path := noteEnv(t, "worker-t1")
	storeMessage(t, env)
	err := claude.AppendNote(path, "m1", "From main:\nPlease rebase.")
	if err != nil {
		t.Fatalf("AppendNote: %s", err)
	}
	// A file in place of the folder of stored texts makes the read of them fail.
	texts := filepath.Join(env("SFY_HOME"), "outbox")
	err = os.MkdirAll(texts, 0o700)
	if err != nil {
		t.Fatalf("MkdirAll: %s", err)
	}
	err = os.WriteFile(filepath.Join(texts, "worker-t1"), nil, 0o600)
	if err != nil {
		t.Fatalf("WriteFile: %s", err)
	}

	code, _, _ := noteHookRun(env, "note")

	note, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %s", err)
	}
	if code != 1 || !strings.Contains(string(note), "Please rebase.") {
		t.Fatalf("code %d, note file %q", code, note)
	}
}

func TestTheDrainSkipsAGivenMessage(t *testing.T) {
	cases := []struct {
		name string
		// entry is the state of the stored text of m1. It is empty when sfy keeps none.
		entry    string
		wantCode int
		wantErr  string
	}{
		{name: "given, as sfy inbox leaves it", entry: "given"},
		{name: "queued repeat", entry: "queued", wantCode: 2, wantErr: "From main:\nPlease rebase.\n"},
		{name: "no entry", wantCode: 2, wantErr: "From main:\nPlease rebase.\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env, path := noteEnv(t, "worker-t1")
			st := storeMessage(t, env)
			err := claude.AppendNote(path, "m1", "From main:\nPlease rebase.")
			if err != nil {
				t.Fatalf("AppendNote: %s", err)
			}
			if c.entry != "" {
				err = st.SaveText(store.Text{ID: "m1", To: "worker-t1", Kind: "message", State: c.entry, Sends: 1})
				if err != nil {
					t.Fatalf("SaveText: %s", err)
				}
			}

			code, _, errb := noteHookRun(env, "note")

			if code != c.wantCode || errb != c.wantErr {
				t.Fatalf("code %d, stderr %q", code, errb)
			}
		})
	}
}

// A note has no inbox file, so its stored text alone says whether the drain prints it.
func TestTheDrainPrintsANoteOnlyWhileItIsQueued(t *testing.T) {
	cases := []struct {
		state    string
		wantCode int
		wantErr  string
	}{
		{state: "queued", wantCode: 2, wantErr: "Go on.\n"},
		{state: "given"},
	}
	for _, c := range cases {
		t.Run(c.state, func(t *testing.T) {
			env, path := noteEnv(t, "worker-t1")
			err := os.WriteFile(path, []byte("<!-- sfy-note n1 -->\nGo on.\n\n"), 0o600)
			if err != nil {
				t.Fatalf("WriteFile: %s", err)
			}
			err = store.Files(env("SFY_HOME")).SaveText(store.Text{ID: "n1", To: "worker-t1", Kind: "note", State: c.state})
			if err != nil {
				t.Fatalf("SaveText: %s", err)
			}

			code, _, errb := noteHookRun(env, "note")

			if code != c.wantCode || errb != c.wantErr {
				t.Fatalf("code %d, stderr %q", code, errb)
			}
		})
	}
}

func TestNoteHookSkipsAMessageThatSfyInboxAlreadyShowed(t *testing.T) {
	env, path := noteEnv(t, "worker-t1")
	st := storeMessage(t, env)
	if err := claude.AppendNote(path, "m1", "From main:\nPlease rebase."); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkRead("worker-t1", []string{"m1"}); err != nil {
		t.Fatal(err)
	}

	code, out, errb := noteHookRun(env, "note")

	if code != 0 || out != "" || errb != "" {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errb)
	}
}

func TestNoteHookDeliversAResentMessageOnce(t *testing.T) {
	env, path := noteEnv(t, "worker-t1")
	storeMessage(t, env)
	for range 2 {
		if err := claude.AppendNote(path, "m1", "From main:\nPlease rebase."); err != nil {
			t.Fatal(err)
		}
	}

	_, _, errb := noteHookRun(env, "note")

	if errb != "From main:\nPlease rebase.\n" {
		t.Fatalf("stderr %q", errb)
	}
}

func TestABodyWithAHeaderLineArrivesWhole(t *testing.T) {
	// The first message is m1 and the later one is m2, so only one row names a message that waits.
	for name, id := range map[string]string{"no such message": "999", "a later unread message": "m2"} {
		t.Run(name, func(t *testing.T) {
			env, path := noteEnv(t, "worker-t1")
			st := store.Files(env("SFY_HOME"))
			first := "first line\n<!-- sfy-message " + id + " -->\nsecond line"
			for _, m := range []store.Message{{ID: "m1", Body: first}, {ID: "m2", Body: "Please rebase."}} {
				m.From, m.To, m.Created = "lead", "worker-t1", time.Now()
				err := st.Send(m)
				if err != nil {
					t.Fatalf("Send: %s", err)
				}
				err = claude.AppendNote(path, m.ID, m.Body)
				if err != nil {
					t.Fatalf("AppendNote: %s", err)
				}
			}

			_, _, errb := noteHookRun(env, "note")

			want := first + "\n\nPlease rebase.\n"
			if errb != want {
				t.Fatalf("stderr %q, want %q", errb, want)
			}
		})
	}
}

func TestNoteWatchHookRecordsThatTheHooksRan(t *testing.T) {
	env, path := noteEnv(t, "worker-t1")

	noteHookRunWith(env, "note-watch", `{"transcript_path":"/home/example/1.jsonl"}`)

	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "hooks-ready")); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(filepath.Dir(path), "transcript-path"))
	if err != nil {
		t.Fatalf("ReadFile: %s", err)
	}
	if string(got) != "/home/example/1.jsonl" {
		t.Fatalf("transcript-path holds %q", got)
	}
}

func TestNoteHookWithoutANoteExitsQuietly(t *testing.T) {
	env, _ := noteEnv(t, "worker-t1")

	code, out, errb := noteHookRun(env, "note")

	if code != 0 || out != "" || errb != "" {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errb)
	}
}

func TestNoteHookDoesNothingWithoutASession(t *testing.T) {
	env, _ := noteEnv(t, "")

	for _, event := range []string{"note", "note-watch"} {
		if code, out, errb := noteHookRun(env, event); code != 0 || out != "" || errb != "" {
			t.Errorf("%s: code %d, stdout %q, stderr %q", event, code, out, errb)
		}
	}
}

func TestNoteWatchHookNamesTheSessionsNoteFile(t *testing.T) {
	env, path := noteEnv(t, "worker-t1")

	code, out, _ := noteHookRun(env, "note-watch")

	if code != 0 || !strings.Contains(out, `"watchPaths":["`+path+`"]`) {
		t.Fatalf("code %d, stdout %q", code, out)
	}
}

func TestNoteWatchHookNamesTheEventOfItsInput(t *testing.T) {
	for _, tc := range []struct{ stdin, want string }{
		{`{"hook_event_name":"CwdChanged"}`, "CwdChanged"},
		{`{"hook_event_name":"SessionStart"}`, "SessionStart"},
		{`{}`, "SessionStart"},
		{``, "SessionStart"},
	} {
		env, _ := noteEnv(t, "worker-t1")

		_, out, _ := noteHookRunWith(env, "note-watch", tc.stdin)

		if !strings.Contains(out, `"hookEventName":"`+tc.want+`"`) {
			t.Errorf("input %q: stdout %q", tc.stdin, out)
		}
	}
}

func TestTurnEndedHookDeliversAQueuedNoteAndKeepsTheTurnGoing(t *testing.T) {
	env, path := noteEnv(t, "worker-t1")
	if err := claude.AppendNote(path, "", "From main:\nPlease rebase."); err != nil {
		t.Fatal(err)
	}

	code, _, errb := noteHookRun(env, "turn-ended")

	if code != 2 || !strings.HasPrefix(errb, "From main:\nPlease rebase.") {
		t.Fatalf("code %d, stderr %q", code, errb)
	}
}

// socketEnv returns the env of worker-t1 and a short factory folder, because a socket path has a length limit.
func socketEnv(t *testing.T) (func(string) string, string) {
	t.Helper()
	home, err := os.MkdirTemp("", "fc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	if err := os.MkdirAll(filepath.Join(home, "sessions", "worker-t1"), 0o700); err != nil {
		t.Fatal(err)
	}
	return envOf(map[string]string{"SFY_HOME": home, "SFY_AGENT": "worker-t1"}), home
}

// fakeSfy listens on the socket in home, records the command of each request and answers OK.
func fakeSfy(t *testing.T, home string) *[]string {
	t.Helper()
	commands, _ := fakeSfyAnswering(t, home, "")
	return commands
}

// fakeSfyAnswering is fakeSfy with an answer text. It also returns the body of each request.
func fakeSfyAnswering(t *testing.T, home, text string) (*[]string, *[]string) {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "unix", filepath.Join(home, "sfy.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	var commands, bodies []string
	var mu sync.Mutex
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			var req protocol.Request
			if json.NewDecoder(bufio.NewReader(conn)).Decode(&req) == nil {
				mu.Lock()
				commands = append(commands, strings.Join(append([]string{req.Command}, req.Args...), " "))
				bodies = append(bodies, req.Body)
				mu.Unlock()
			}
			_ = json.NewEncoder(conn).Encode(protocol.Answer{OK: true, Text: text})
			_ = conn.Close()
		}
	}()
	return &commands, &bodies
}

func TestTurnEndedHookTellsSfyWhichTextItTook(t *testing.T) {
	env, home := socketEnv(t)
	path, _ := claude.NotePath(home, "worker-t1")
	commands, bodies := fakeSfyAnswering(t, home, "")
	if err := claude.AppendNote(path, "", "From main:\nPlease rebase."); err != nil {
		t.Fatal(err)
	}

	code, _, _ := noteHookRun(env, "turn-ended")

	want := []string{"From main:\nPlease rebase."}
	if code != 2 || !slices.Equal(*commands, []string{"hook took"}) || !slices.Equal(*bodies, want) {
		t.Fatalf("code %d, commands %q, bodies %q", code, *commands, *bodies)
	}
}

// silentSfy listens on the socket in home, reads each request and never answers. It returns the channel that gets each request.
func silentSfy(t *testing.T, home string) <-chan protocol.Request {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "unix", filepath.Join(home, "sfy.sock"))
	if err != nil {
		t.Fatalf("Listen: %s", err)
	}
	t.Cleanup(func() { _ = l.Close() })
	reports := make(chan protocol.Request, 1)
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { _ = conn.Close() })
			var req protocol.Request
			if json.NewDecoder(conn).Decode(&req) == nil {
				reports <- req
			}
		}
	}()
	return reports
}

// Claude Code kills a hook after 10 seconds, so the hook stops waiting for sfy and gives its text.
func TestAHookPrintsItsTextAfterAReportThatGetsNoAnswer(t *testing.T) {
	for _, event := range []string{"note", "turn-ended"} {
		t.Run(event, func(t *testing.T) {
			env, home := socketEnv(t)
			storeMessage(t, env)
			path, _ := claude.NotePath(home, "worker-t1")
			err := claude.AppendNote(path, "m1", "From main:\nPlease rebase.")
			if err != nil {
				t.Fatalf("AppendNote: %s", err)
			}
			reports := silentSfy(t, home)
			type result struct {
				code int
				errb string
			}
			done := make(chan result, 1)
			deadline := time.After(2 * time.Second)

			go func() {
				code, _, errb := noteHookRun(env, event)
				done <- result{code, errb}
			}()

			select {
			case <-reports:
			case <-deadline:
				t.Fatal("no report within 2 seconds")
			}
			var got result
			select {
			case got = <-done:
			case <-deadline:
				t.Fatal("the hook did not exit within 2 seconds")
			}
			if got.code != 2 || got.errb != "From main:\nPlease rebase.\n" {
				t.Fatalf("code %d, stderr %q", got.code, got.errb)
			}
		})
	}
}

func TestTurnEndedHookWithoutANoteReportsTheTurnEnd(t *testing.T) {
	env, home := socketEnv(t)
	commands := fakeSfy(t, home)

	code, _, _ := noteHookRun(env, "turn-ended")

	if code != 0 || !slices.Equal(*commands, []string{"hook turn-ended"}) {
		t.Fatalf("code %d, commands %q", code, *commands)
	}
}

func TestTheStopInputOfCodexReportsTheTurnEnd(t *testing.T) {
	env, home := socketEnv(t)
	commands := fakeSfy(t, home)

	code, out, errb := noteHookRunWith(env, "turn-ended", `{"session_id":"019a1b2c-3d4e-7f50-8a9b-0c1d2e3f4a5b","turn_id":"1",`+
		`"transcript_path":null,"cwd":"/w","hook_event_name":"Stop","model":"gpt","permission_mode":"default",`+
		`"stop_hook_active":false,"last_assistant_message":"Done."}`)

	// Codex fails a Stop hook that exits with 0 and prints text that is no JSON.
	if code != 0 || out != "" || errb != "" || !slices.Equal(*commands, []string{"hook turn-ended"}) {
		t.Fatalf("code %d, stdout %q, stderr %q, commands %q", code, out, errb, *commands)
	}
}

func TestPermissionHookWrapsTheDenialReasonForClaude(t *testing.T) {
	env, home := socketEnv(t)
	_, bodies := fakeSfyAnswering(t, home, "why")
	var shellCommand string
	send := func(_ string, req protocol.Request, _ func(string) string) int {
		shellCommand = req.ShellCommand
		return exitOK
	}
	input := `{"tool_name":"Bash","tool_input":{"command":"ls"}}`
	if _, err := Run([]string{"permission"}, env, strings.NewReader(input), &bytes.Buffer{}, &bytes.Buffer{}, func() protocol.Caller { return protocol.Caller{} }, send); err != nil || shellCommand != "ls" {
		t.Fatalf("shell command %q, %v", shellCommand, err)
	}

	code, out, _ := noteHookRunWith(env, "permission", input)

	var got struct {
		Out struct {
			Decision struct{ Behavior, Message string } `json:"decision"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("stdout %q: %v", out, err)
	}
	if code != 0 || !slices.Equal(*bodies, []string{"Tool: Bash. Command: ls"}) || got.Out.Decision.Behavior != "deny" || got.Out.Decision.Message != "why" {
		t.Fatalf("code %d, bodies %q, stdout %q", code, *bodies, out)
	}
}

func TestPermissionHookPrintsNothingWhenSfyDecidesNothing(t *testing.T) {
	env, home := socketEnv(t)
	fakeSfy(t, home)

	code, out, _ := noteHookRunWith(env, "permission", `{"tool_name":"Bash","tool_input":{"command":"ls"}}`)

	if code != 0 || out != "" {
		t.Fatalf("code %d, stdout %q", code, out)
	}
}

func TestStartedAgentsRunOnlyTheirOwnHookForms(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want bool
	}{
		{"session event", []string{"idle"}, true},
		{"note", []string{"note"}, true},
		{"session start", []string{"session-start"}, true},
		{"tool done", []string{"tool-done"}, true},
		{"user permission", []string{"--user", "permission"}, true},
		{"user turn-ended", []string{"--user", "turn-ended"}, true},
		{"user idle", []string{"--user", "idle"}, true},
		{"free event", []string{"x"}, false},
		{"user free event", []string{"--user", "x"}, false},
		{"user note", []string{"--user", "note"}, false},
		{"no event", nil, false},
		{"too many words", []string{"idle", "x"}, false},
	}
	for _, c := range cases {
		if got := Own(c.args); got != c.want {
			t.Errorf("%s: Own = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestUserHookRequestCarriesTheTokenOfTheLead(t *testing.T) {
	home := t.TempDir()
	token, err := identity.Folder{Home: home}.Issue("lead")
	if err != nil {
		t.Fatal(err)
	}
	if err := registration.Write(home, registration.Record{ID: "s-main"}); err != nil {
		t.Fatal(err)
	}
	env := envOf(map[string]string{"SFY_HOME": home})
	var sent []protocol.Request
	send := func(_ string, req protocol.Request, _ func(string) string) int {
		sent = append(sent, req)
		return exitOK
	}

	code, err := Run([]string{"--user", "idle"}, env, strings.NewReader(`{"session_id":"s-main"}`), &bytes.Buffer{}, &bytes.Buffer{}, nil, send)

	if err != nil || code != exitOK || len(sent) != 1 {
		t.Fatalf("code %d, err %v, sent %d", code, err, len(sent))
	}
	if want := (protocol.Caller{Agent: "lead", Token: token}); sent[0].Caller != want {
		t.Fatalf("caller %+v, want %+v", sent[0].Caller, want)
	}
}

// No sfy process listens here, so only the hook command itself can write the dialog marker.
func TestHooksSetAndRemoveTheDialogMarkerWithoutASfyProcess(t *testing.T) {
	const session = `{"session_id":"s-main"}`
	tests := []struct {
		name, agent string
		args        []string
		before      bool
		want        bool
	}{
		{name: "permission prompt", agent: "lead", args: []string{"permission"}, want: true},
		{name: "permission prompt of a registered lead", args: []string{"--user", "permission"}, want: true},
		{name: "denied call of a worker", agent: "worker-t1", args: []string{"permission"}},
		{name: "submitted prompt", agent: "lead", args: []string{"busy"}, before: true},
		{name: "finished tool call", agent: "lead", args: []string{"tool-done"}, before: true},
		{name: "turn end", agent: "lead", args: []string{"turn-ended"}, before: true},
		{name: "idle report of a registered lead", args: []string{"--user", "idle"}, before: true},
		{name: "starting tool call", agent: "lead", args: []string{"working"}, before: true, want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			st := store.Files(home)
			if err := registration.Write(home, registration.Record{ID: "s-main"}); err != nil {
				t.Fatal(err)
			}
			if err := st.SetDialog(protocol.Lead, tc.before); err != nil {
				t.Fatal(err)
			}

			runWith(envOf(map[string]string{"SFY_HOME": home, "SFY_AGENT": tc.agent}), tc.args, session)

			open, err := st.DialogOpen(protocol.Lead)
			if err != nil || open != tc.want {
				t.Fatalf("dialog open %v, error %v, want %v", open, err, tc.want)
			}
		})
	}
}

// The sfy process must hear that the marker is missing, because it would read the dialog as closed.
func TestPermissionHookReportsAMarkerThatItCannotWrite(t *testing.T) {
	home := t.TempDir()
	// A file in place of the folder of the session folders makes the write fail.
	if err := os.WriteFile(filepath.Join(home, "sessions"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var sent protocol.Request
	send := func(_ string, req protocol.Request, _ func(string) string) int { sent = req; return exitOK }
	var errb bytes.Buffer
	env := envOf(map[string]string{"SFY_HOME": home, "SFY_AGENT": "lead"})
	caller := func() protocol.Caller { return protocol.Caller{Agent: "lead"} }

	_, err := Run([]string{"permission"}, env, strings.NewReader("{}"), &bytes.Buffer{}, &errb, caller, send)

	if err != nil || !slices.Equal(sent.Args, []string{protocol.Unmarked}) || !strings.Contains(errb.String(), "dialog marker") {
		t.Fatalf("args %q, stderr %q, error %v", sent.Args, errb.String(), err)
	}
}

func TestUserHookActsForTheFactoryThatRegisteredTheSessionAmongTwoOfOneFolder(t *testing.T) {
	user, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(user, "web")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(user, ".sfy", "factories", "web")
	other := filepath.Join(user, ".sfy", "factories", "ex-web")
	for _, home := range []string{plain, other} {
		if err := os.MkdirAll(home, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, "folder"), []byte(work+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := (identity.Folder{Home: home}).Issue("lead"); err != nil {
			t.Fatal(err)
		}
	}
	if err := registration.Write(plain, registration.Record{ID: "s-main"}); err != nil {
		t.Fatal(err)
	}
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(work); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
	var homes []string
	send := func(home string, _ protocol.Request, _ func(string) string) int {
		homes = append(homes, home)
		return exitOK
	}

	code, err := Run([]string{"--user", "idle"}, envOf(map[string]string{"HOME": user}), strings.NewReader(`{"session_id":"s-main"}`), &bytes.Buffer{}, &bytes.Buffer{}, nil, send)

	if err != nil || code != exitOK || !slices.Equal(homes, []string{plain}) {
		t.Fatalf("code %d, err %v, sent to %v, want only %s", code, err, homes, plain)
	}
}

func TestNoteHookReportsTheTextThatItTook(t *testing.T) {
	cases := []struct {
		name         string
		note         string
		wantCode     int
		wantCommands []string
		wantBodies   []string
	}{
		{"waiting note", "From main:\nPlease rebase.", 2, []string{"hook took m1"}, []string{"From main:\nPlease rebase."}},
		{"empty file", "", 0, nil, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env, home := socketEnv(t)
			path, _ := claude.NotePath(home, "worker-t1")
			commands, bodies := fakeSfyAnswering(t, home, "")
			if c.note != "" {
				err := store.Files(home).Send(store.Message{ID: "m1", From: "main", To: "worker-t1", Body: "Please rebase."})
				if err != nil {
					t.Fatalf("Send: %s", err)
				}
				err = claude.AppendNote(path, "m1", c.note)
				if err != nil {
					t.Fatalf("AppendNote: %s", err)
				}
			}

			code, _, _ := noteHookRun(env, "note")

			if code != c.wantCode || !slices.Equal(*commands, c.wantCommands) || !slices.Equal(*bodies, c.wantBodies) {
				t.Fatalf("code %d, commands %q, bodies %q", code, *commands, *bodies)
			}
		})
	}
}

func TestWorkingHookReportsATurnOfTheMainConversation(t *testing.T) {
	cases := []struct {
		name         string
		stdin        string
		wantCommands []string
	}{
		{"main conversation", `{"hook_event_name":"PreToolUse","tool_name":"Bash"}`, []string{"hook working"}},
		{"subagent", `{"hook_event_name":"PreToolUse","agent_id":"a1"}`, nil},
		{"broken json", `{"agent_id"`, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env, home := socketEnv(t)
			commands := fakeSfy(t, home)

			code, out, errb := noteHookRunWith(env, "working", c.stdin)

			if code != 0 || out != "" || errb != "" || !slices.Equal(*commands, c.wantCommands) {
				t.Fatalf("code %d, stdout %q, stderr %q, commands %q", code, out, errb, *commands)
			}
		})
	}
}

func TestToolDoneHookReportsAFinishedToolCallOfTheMainConversation(t *testing.T) {
	cases := []struct {
		name         string
		stdin        string
		wantCommands []string
	}{
		{"main conversation", `{"hook_event_name":"PostToolUse","tool_name":"Bash"}`, []string{"hook tool-done"}},
		{"subagent", `{"hook_event_name":"PostToolUse","agent_id":"a1"}`, nil},
		{"broken json", `{"agent_id"`, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env, home := socketEnv(t)
			commands := fakeSfy(t, home)

			code, out, errb := noteHookRunWith(env, "tool-done", c.stdin)

			if code != 0 || out != "" || errb != "" || !slices.Equal(*commands, c.wantCommands) {
				t.Fatalf("code %d, stdout %q, stderr %q, commands %q", code, out, errb, *commands)
			}
		})
	}
}

// A lead's tool call waits for these two hooks, so a report that fails must not refuse the call.
// They exit with 0 and print no decision, which Claude Code reads from stdout.
func TestToolCallHooksDropAReportThatFails(t *testing.T) {
	cases := []struct {
		name    string
		event   string
		listens bool
	}{
		{"working without a sfy process", "working", false},
		{"tool done without a sfy process", "tool-done", false},
		{"working with a sfy process that never answers", "working", true},
		{"tool done with a sfy process that never answers", "tool-done", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env, home := socketEnv(t)
			if c.listens {
				var lc net.ListenConfig
				l, err := lc.Listen(context.Background(), "unix", filepath.Join(home, "sfy.sock"))
				if err != nil {
					t.Fatalf("Listen: %s", err)
				}
				t.Cleanup(func() { _ = l.Close() })
				// The listener accepts the report and keeps the connection open without an answer.
				go func() {
					conn, err := l.Accept()
					if err != nil {
						return
					}
					t.Cleanup(func() { _ = conn.Close() })
				}()
			}
			start := time.Now()

			code, out, errb := noteHookRunWith(env, c.event, `{"tool_name":"Bash"}`)

			took := time.Since(start)
			lines := strings.Count(errb, "\n")
			if code != 0 || out != "" || lines != 1 {
				t.Fatalf("code %d, stdout %q, stderr %q", code, out, errb)
			}
			if took > 1500*time.Millisecond {
				t.Fatalf("the hook took %s", took)
			}
		})
	}
}

func TestRunReportsAFormThatMatchesNoHook(t *testing.T) {
	for _, args := range [][]string{nil, {"idle", "x"}, {"--user", "bogus"}} {
		_, err := Run(args, envOf(nil), strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{}, nil, nil)
		var ue *UsageError
		if !errors.As(err, &ue) {
			t.Errorf("%q: err %v, want a usage error", args, err)
		}
	}
}
