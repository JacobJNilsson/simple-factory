// Package hookcmd runs the commands that the hooks of an agent CLI start, such as "sfy hook turn-ended".
// Codex gives its hooks the input fields of Claude Code, so its hooks run these commands too.
package hookcmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/identity"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/provider/claude"
	"github.com/JacobJNilsson/simple-factory/internal/provider/codex"
	"github.com/JacobJNilsson/simple-factory/internal/server"
	"github.com/JacobJNilsson/simple-factory/internal/store"
)

// Exit codes of Run.
const (
	exitOK     = 0
	exitFailed = 1
	// exitWake is the code that makes Claude Code give a background hook's stderr to the agent.
	exitWake = 2
)

// sessionEvents lists the hook events that the settings of a started session run.
var sessionEvents = []string{"turn-ended", "permission", "idle", "busy", "working", "tool-done", "note", "note-watch", "session-start"}

// userEvents lists the events that the hooks in the user settings report.
var userEvents = []string{"turn-ended", "permission", "idle", "busy"}

// UsageError reports a hook command line that matches none of the forms.
type UsageError struct{ Msg string }

func (e *UsageError) Error() string { return e.Msg }

// Sender sends a request to the sfy process of the factory folder home, prints the answer and returns the exit code.
// It passes the answer text through reply first. A nil reply keeps the text.
type Sender func(home string, req protocol.Request, reply func(string) string) int

// Own reports whether args, the words after "hook", are a form that a started session's own hooks run.
// The user settings run "hook --user <event>" in every session, and that form stays silent for a started agent.
func Own(args []string) bool {
	if len(args) == 1 {
		return slices.Contains(sessionEvents, args[0])
	}
	return len(args) == 2 && args[0] == "--user" && slices.Contains(userEvents, args[1])
}

// Run executes one hook command and returns the exit code. args are the words after "hook".
// caller names the session that runs the hook. send reports to the sfy process.
// A command line that matches no form returns a *UsageError.
func Run(args []string, env func(string) string, stdin io.Reader, stdout, stderr io.Writer, caller func() protocol.Caller, send Sender) (int, error) {
	switch {
	case len(args) == 2 && args[0] == "--user":
		return userHook(args[1], env, stdin, stderr, send)
	case len(args) != 1:
		return exitFailed, &UsageError{`wrong arguments for "hook"`}
	case args[0] == "note" || args[0] == "note-watch":
		return noteHook(args[0], env, stdin, stdout, stderr, caller), nil
	case args[0] == "session-start":
		return sessionStartHook(env, stdin, stderr), nil
	case args[0] == "working":
		return workingHook(env, stdin, stderr, caller), nil
	case args[0] == "tool-done":
		return toolDoneHook(env, stdin, stderr, caller), nil
	case args[0] == "merge-guard":
		return mergeGuardHook(env, stdin, stderr), nil
	case args[0] == "turn-ended":
		return turnEndedHook(env, stdin, stderr, caller, send)
	}
	req, err := request(args[0], stdin, caller())
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "sfy: %v\n", err)
		return exitFailed, nil
	}
	markDialog(config.Home(env), agentName(env), &req, stderr)
	return send(config.Home(env), req, replyFor(args[0])), nil
}

// markDialog sets or removes the dialog marker of the lead for the report req, before the sfy process hears of it.
// So the marker is also right after a kill of that process. A worker or a reviewer waits at no dialog, because sfy denies its prompts.
func markDialog(home, agent string, req *protocol.Request, stderr io.Writer) {
	open := req.Command == "hook permission"
	closes := []string{"hook busy", "hook tool-done", "hook turn-ended", "hook idle"}
	if agent != protocol.Lead || (!open && !slices.Contains(closes, req.Command)) {
		return
	}
	if err := store.Files(home).SetDialog(agent, open); err != nil {
		_, _ = fmt.Fprintf(stderr, "sfy: cannot write the dialog marker: %v\n", err)
		// A marker that stays after a close already counts as open.
		if open {
			req.Args = []string{protocol.Unmarked}
		}
	}
}

// request builds the request that reports a hook event to the sfy process. It reads all of stdin.
func request(event string, stdin io.Reader, caller protocol.Caller) (protocol.Request, error) {
	body, err := io.ReadAll(stdin)
	if err != nil {
		return protocol.Request{}, err
	}
	req := protocol.Request{Caller: caller, Command: "hook " + event, Body: claude.HookBody(event, body)}
	if event == "permission" {
		// An input that does not parse names no command.
		in, _ := claude.ParseHookInput(body)
		req.ShellCommand = in.ToolInput.Command
	}
	return req, nil
}

// replyFor returns the function that turns the sfy process's answer to an event into the output that Claude Code reads.
func replyFor(event string) func(string) string {
	return func(text string) string { return claude.HookReply(event, text) }
}

// userHook reports an event that comes from the user settings.
// The user settings reach every session of the user, so the hook acts only for the registered lead.
// It acts for no other session and for no agent that sfy started. It makes no socket call then, and it prints nothing.
func userHook(event string, env func(string) string, stdin io.Reader, stderr io.Writer, send Sender) (int, error) {
	if !slices.Contains(userEvents, event) {
		return exitFailed, &UsageError{fmt.Sprintf("unknown hook event %q", event)}
	}
	if env("SFY_AGENT") != "" {
		return exitOK, nil
	}
	body, err := io.ReadAll(stdin)
	if err != nil {
		return exitFailed, err
	}
	session := claude.HookSession(body)
	for _, home := range userHookHomes(env) {
		c := identity.Folder{Home: home}.Resolve(identity.Claim{Session: session})
		if c.Agent != protocol.Lead {
			continue
		}
		req := protocol.Request{Caller: c, Command: "hook " + event, Body: claude.HookBody(event, body)}
		markDialog(home, c.Agent, &req, stderr)
		return send(home, req, replyFor(event)), nil
	}
	return exitOK, nil
}

// userHookHomes returns the factory folders that the user hook tries, in order.
// SFY_HOME names one. Otherwise they are all the factory folders of the working folder, and the default factory when it has none.
func userHookHomes(env func(string) string) []string {
	if h := env("SFY_HOME"); h != "" {
		return []string{h}
	}
	if cwd, err := os.Getwd(); err == nil {
		if homes := config.FactoriesAt(env("HOME"), cwd); len(homes) > 0 {
			return homes
		}
	}
	return []string{config.DefaultHome(env("HOME"))}
}

// mergeGuardHook is the PreToolUse hook of the lead. It exits with exitWake, which blocks the tool call, for a hand push, merge or rebase in a no-merge repo.
// It reads the repo config on each call. A config that cannot be read, and a folder that a shell expansion hides, count as no-merge.
func mergeGuardHook(env func(string) string, stdin io.Reader, stderr io.Writer) int {
	raw, _ := io.ReadAll(stdin)
	in, err := claude.ParseHookInput(raw)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "sfy: merge guard cannot read the hook input: %v\n", err)
		return exitWake
	}
	targets := claude.MergeTargets(in.ToolInput.Command, in.Cwd, env("HOME"))
	if len(targets) == 0 {
		return exitOK
	}
	home := config.Home(env)
	cfg, err := config.LoadFactory(home, env("HOME"))
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "sfy: merge guard cannot read the config, so it blocks %s: %v\n", targets[0].Command, err)
		return exitWake
	}
	for _, t := range targets {
		if t.Unknown {
			_, _ = fmt.Fprintf(stderr, "sfy: blocked %s, because its folder comes from a shell expansion and sfy cannot check whether the repo is no-merge. Write the folder out.\n", t.Command)
			return exitWake
		}
		repo, err := config.ForRepo(cfg, env("HOME"), config.WorkFolder(home), t.Folder)
		if err != nil || repo.NoMerge {
			_, _ = fmt.Fprintf(stderr, "sfy: blocked %s in %s. The repo is set to no-merge, or its per-repo settings cannot be read. Leave the merge to the operator and tell the operator.\n", t.Command, t.Folder)
			return exitWake
		}
	}
	return exitOK
}

// agentName returns the session name in SFY_AGENT. A lead that started before the rename has the old name there.
func agentName(env func(string) string) string { return protocol.AgentName(env("SFY_AGENT")) }

// noteHook runs the two hooks that deliver notes through the session's note file. It needs no sfy process.
// note-watch prints the SessionStart or CwdChanged output that names the file. note prints the file's text to stderr, reports the take and exits with exitWake.
// A caller with no session name, such as a registered lead, gets no output and exit code 0.
func noteHook(event string, env func(string) string, stdin io.Reader, stdout, stderr io.Writer, caller func() protocol.Caller) int {
	path, ok := claude.NotePath(config.Home(env), agentName(env))
	if !ok {
		return exitOK
	}
	if event == "note-watch" {
		// A field that the input lacks stays empty.
		var in struct {
			Event      string `json:"hook_event_name"`
			Transcript string `json:"transcript_path"`
		}
		_ = json.NewDecoder(stdin).Decode(&in)
		out, err := claude.WatchNote(path, in.Event, in.Transcript)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "sfy: %v\n", err)
			return exitFailed
		}
		_, _ = fmt.Fprintln(stdout, out)
		return exitOK
	}
	took, err := takeNote(env, path, stderr, caller)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "sfy: %v\n", err)
	}
	switch {
	case took:
		return exitWake
	case err != nil:
		return exitFailed
	}
	return exitOK
}

// sessionStartHook is the SessionStart hook of a Codex session. It records the start and the id that resumes the conversation.
// It needs no sfy process, and it prints nothing to stdout, because Codex gives that text to the model.
func sessionStartHook(env func(string) string, stdin io.Reader, stderr io.Writer) int {
	// A caller with no session name has no session folder.
	if _, ok := claude.NotePath(config.Home(env), agentName(env)); !ok {
		return exitOK
	}
	body, err := io.ReadAll(stdin)
	if err == nil {
		err = codex.RecordStart(config.Home(env), agentName(env), claude.HookSession(body))
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "sfy: %v\n", err)
		return exitFailed
	}
	return exitOK
}

// workingHook is the PreToolUse hook that tells sfy a turn runs, so the busy flag recovers at the next tool call.
// A tool call of a subagent says nothing about the session, which may be idle then.
// It always exits with 0 and prints nothing to stdout, so it never blocks the tool call.
func workingHook(env func(string) string, stdin io.Reader, stderr io.Writer, caller func() protocol.Caller) int {
	return reportMainConversation("hook working", env, stdin, stderr, caller)
}

// toolDoneHook is the PostToolUse hook that tells sfy a tool call of the lead finished, so a prompt that the call needed is closed.
// It limits its report as workingHook does.
func toolDoneHook(env func(string) string, stdin io.Reader, stderr io.Writer, caller func() protocol.Caller) int {
	return reportMainConversation("hook tool-done", env, stdin, stderr, caller)
}

// toolCallReportTimeout limits the report of a tool call, because the tool call waits for the hook.
// It is well below the hook's own timeout, after which Claude Code refuses the call.
const toolCallReportTimeout = time.Second

// reportMainConversation sends command to the sfy process when the hook input comes from the main conversation, and always returns exitOK.
// A report that fails or takes too long is dropped with one line on stderr.
func reportMainConversation(command string, env func(string) string, stdin io.Reader, stderr io.Writer, caller func() protocol.Caller) int {
	raw, _ := io.ReadAll(stdin)
	if in, err := claude.ParseHookInput(raw); err == nil && in.AgentID == "" {
		req := protocol.Request{Caller: caller(), Command: command}
		markDialog(config.Home(env), agentName(env), &req, stderr)
		if _, err := server.CallWithin(socketPath(env), req, toolCallReportTimeout); err != nil {
			_, _ = fmt.Fprintf(stderr, "sfy: dropped the report %q: %v\n", command, err)
		}
	}
	return exitOK
}

// tookReportTimeout limits the report of taken text.
// Claude Code kills the hook after 10 seconds, and it then gets neither the printed text nor the exit code.
const tookReportTimeout = time.Second

// reportTook tells the sfy process which text the hook took from the note file. The report is no proof that a turn runs.
// A failed report is silent, because the agent could read a line about it on stderr as a part of the text.
func reportTook(env func(string) string, caller protocol.Caller, text string, ids []string) {
	req := protocol.Request{Caller: caller, Command: "hook took", Args: ids, Body: text}
	_, _ = server.CallWithin(socketPath(env), req, tookReportTimeout)
}

// socketPath returns the socket of the sfy process of the session's factory.
func socketPath(env func(string) string) string {
	return filepath.Join(config.Home(env), "sfy.sock")
}

// takeNote empties the note file at path, prints the text that still waits to stderr and reports it to the sfy process.
// It reports whether text waited.
// The messages stay unread, because only sfy knows whether their text arrived.
func takeNote(env func(string) string, path string, stderr io.Writer, caller func() protocol.Caller) (bool, error) {
	var text string
	var ids []string
	// waitingText runs while the file still holds the text. Otherwise a tick of sfy could count the send first, and the hook would skip the message.
	err := claude.DrainNote(path, func(entries []claude.Entry) (err error) {
		text, ids, err = waitingText(store.Files(config.Home(env)), agentName(env), entries)
		return err
	})
	if err != nil || text == "" {
		return false, err
	}
	_, _ = fmt.Fprintln(stderr, text)
	reportTook(env, caller(), text, ids)
	return true, nil
}

// turnEndedHook is the Stop hook of a started session. It drains the note file first, so a message that came during the turn reaches the agent at the turn end at the latest.
// When text waits, it prints the text to stderr, reports the take to sfy and exits with exitWake, which keeps the turn going.
// Otherwise it reports the turn end. A failed drain never blocks the turn end.
func turnEndedHook(env func(string) string, stdin io.Reader, stderr io.Writer, caller func() protocol.Caller, send Sender) (int, error) {
	req, err := request("turn-ended", stdin, caller())
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "sfy: %v\n", err)
		return exitFailed, nil
	}
	if path, ok := claude.NotePath(config.Home(env), agentName(env)); ok {
		took, err := takeNote(env, path, stderr, func() protocol.Caller { return req.Caller })
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "sfy: %v\n", err)
		}
		// The turn goes on, so sfy must not hear of a turn end and count the session as waiting.
		if took {
			return exitWake, nil
		}
	}
	markDialog(config.Home(env), agentName(env), &req, stderr)
	return send(config.Home(env), req, replyFor("turn-ended")), nil
}

// waitingText returns the text of the entries that still wait, with their ids.
// An entry without an id always waits. An entry adds nothing when an earlier entry had its id.
func waitingText(st store.Store, agent string, entries []claude.Entry) (string, []string, error) {
	waits := map[string]bool{}
	if slices.ContainsFunc(entries, func(e claude.Entry) bool { return e.ID != "" }) {
		var err error
		if waits, err = waitingIDs(st, agent); err != nil {
			return "", nil, err
		}
	}
	var texts, ids []string
	for _, e := range entries {
		if e.ID != "" {
			if !waits[e.ID] {
				continue
			}
			delete(waits, e.ID)
			ids = append(ids, e.ID)
		}
		texts = append(texts, e.Text)
	}
	return strings.Join(texts, "\n\n"), ids, nil
}

// waitingIDs returns the ids of the messages and plain notes of agent that wait for a drain.
// A message waits while it is unread, and sfy does not count it as given or lost. A note waits only while its stored text is queued.
func waitingIDs(st store.Store, agent string) (map[string]bool, error) {
	msgs, err := st.Unread(agent)
	if err != nil {
		return nil, err
	}
	waits := map[string]bool{}
	for _, m := range msgs {
		waits[m.ID] = true
	}
	stored, err := st.Texts(agent)
	if err != nil {
		return nil, err
	}
	for _, t := range stored {
		switch {
		// A queued text waits for this drain. In any other state, sfy gave it already.
		case t.State != "queued":
			delete(waits, t.ID)
		// A note has no inbox file, so its stored text alone says that it waits.
		case t.Kind == "note":
			waits[t.ID] = true
		}
	}
	return waits, nil
}
