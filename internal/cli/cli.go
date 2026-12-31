// Package cli turns sfy's command line into a request for the sfy process.
package cli

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/identity"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/provider/harness"
	"github.com/JacobJNilsson/simple-factory/internal/server"
)

// Exit codes of Run.
const (
	exitOK         = 0
	exitFailed     = 1
	exitUsage      = 2
	exitNotRunning = 3
)

// ExitNoFactory is the exit code of sfy factory-folder --check when the folder has no factory.
// A program that starts a factory tells that answer apart from a failure by this code alone.
const ExitNoFactory = 4

const usage = `usage:
  sfy                  start sfy (operator only)
  sfy up [--headless] [--new-factory] [--with <folder>]...
                       same as sfy (operator only). --headless starts only the sfy process, detached.
                       --new-factory makes a factory where the folder has factories of other name prefixes only.
                       --with adds a folder of shared settings and prompts to the factory's bases file.
  sfy register         make the running agent session the lead (not for started agents)
  sfy hooks install    add sfy's hooks to the user's Claude Code settings (operator only)
  sfy config [--json]  print the factory's merged settings and prompt files, with the file behind each.
                       --json prints the factory and the settings as JSON, for outside programs
  sfy config --env-tokens
                       list the running sessions that hold a token in the environment
  sfy label [<text>] [--clear] [--undo]
                       show the factory as <text> in sfy status and sfy factories (operator and lead).
                       With no text, print the label. --clear removes it, and --undo brings back the one before.
                       A label is for display only and never addresses a factory.
  sfy factories [--json]
                       list each factory's name, label and working folder (operator and lead).
                       --json lists every factory on the machine with its folder, prefixes and home
  sfy features [--json]
                       list the features of this binary, one name per line, for outside programs.
                       --json adds the release and features of the running sfy process
  sfy help
  sfy task new <file|->
  sfy task list [--archived] [--json]
  sfy task show <id> [--json]
  sfy task edit <id> <file>
  sfy task share <id> <file...>
                       copy files into the task's shared folder, which its worker and reviewers may read (lead only)
  sfy task queue <id>
  sfy task cancel <id>
  sfy task resume <id>
  sfy task feedback <id> <text...>
  sfy task complete <id>
  sfy task integrate <id>
  sfy task release <id>
  sfy task push <id>   the old name of sfy task release
  sfy task archive <id>|--done
                       archive one done or cancelled task, or all of them with --done (operator and lead)
  sfy task remote <id> <url>
                       record the URL that a task pushes to (operator and lead)
  sfy claim take <id> <ref>
                       claim a queued task for a program that works on it outside sfy (operator only)
  sfy claim report <id> <ref> <seq> <event> [<arg>] -
                       apply one event of the program that claimed a task, with its text on stdin
                       (operator only). Exit 3 means that sfy changed nothing, so send the event again.
  sfy claim return <id> <ref>
                       give a claimed task back to this factory's queue (operator and lead)
  sfy send <agent> <text...>
  sfy report done|blocked|progress|pushed <text...>
  sfy verdict pass|fail <text...|->
  sfy inbox
  sfy escalate <id> <text...>
  sfy unstick <agent>  press Escape at a worker's or reviewer's permission prompt (lead only)
  sfy lead command [--cancel] <text...>
                       type one slash command, such as /effort high, into the lead when it waits for input,
                       or hold it until then (operator only). --cancel drops the held commands.
                       sfy refuses /clear, /reset, /new, /exit, /quit and /logout.
  sfy lead type <text...>
                       type the text into the lead as a user turn at once, or hold it while a dialog
                       is open or the lead is starting (operator only). The text may span lines
                       and may not start with /.
  sfy lead interrupt   press Escape once in the lead while it runs a turn (operator only)
  sfy lead status [--ready]
                       print running or not running (operator and lead). --ready prints ready when the lead
                       runs and proved its start, and not ready otherwise.
  sfy status
  sfy pause [<factory>]
                       start no new worker in this factory or the named one. Running sessions end their turn.
  sfy pause --all [--except <factory>,...]
                       pause all factories, except the named ones
  sfy resume [<factory>|--all]
                       end a pause. A lead ends only a pause that the lead of its factory set.
                       A lead pauses or resumes another factory or all only when the operator allowed it.
  sfy pause --allow-others|--deny-others
                       allow this factory's lead to pause other factories, or deny it (operator only)
  sfy down             stop the sfy process, the workers and the reviewers, and keep the lead running (operator only)
  sfy restart [--update] [--headless]
                       restart the sfy process and keep the agents running (--update upgrades sfy first,
                       --headless starts the new process detached and no lead)
  sfy hook <event>
  sfy hook note        print the delivered notes to stderr and exit 2 (a hook of the session's settings)
  sfy hook note-watch  print the SessionStart output that names the note file (a hook of the session's settings)
  sfy hook working     tell sfy that the lead's turn runs (a PreToolUse hook of the lead's settings)
  sfy hook session-start
                       record the id of a Codex session (a SessionStart hook of the session)
  sfy hook tool-done   tell sfy that a tool call of the lead finished (a PostToolUse hook of the lead's settings)
  sfy hook merge-guard block a hand push, merge or rebase in a no-merge repo (a hook of the lead's settings)
  sfy hook --user <event>
  sfy <command> --help print the usage of the command and change nothing (also -h).
                       Put -- before a text that starts with -, unless the text holds a space.

settings:
  ~/.sfy/config.toml holds global keys, such as headless = true, max_workers and check_timeout.
  sfy config prints the merged settings and the file behind each key.
  README.md and docs/configuration.md describe every key:
  https://github.com/JacobJNilsson/simple-factory/blob/main/docs/configuration.md

factories:
  sfy runs the factory of the current folder. SFY_HOME=<folder> picks a factory folder by hand.
  A wrapper command sets SFY_NAME_PREFIX, such as ex-, to reach the factory with that name prefix.
  Without it, sfy takes the folder's factory without a name prefix, or else its only factory.
  The first line of sfy config names the factory.
`

// PrintUsage writes the usage text to w.
func PrintUsage(w io.Writer) {
	_, _ = io.WriteString(w, usage)
}

// Misuse prints msg and the usage to stderr and returns the usage exit code.
func Misuse(stderr io.Writer, msg string) int {
	_, _ = fmt.Fprintf(stderr, "sfy: %s\n%s", msg, usage)
	return exitUsage
}

// usageError reports a command line that matches none of the forms.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

// Agent returns the session name of the caller. A started agent has it in SFY_AGENT.
// A registered agent has no such variable, so the provider names its session, and the registered id maps it to the lead.
// The operator and every other session get an empty name.
func Agent(env func(string) string) string {
	return caller(env).Agent
}

// caller returns the caller that the environment describes, with the secret token that proves its identity to the sfy process.
func caller(env func(string) string) protocol.Caller {
	// A report socket proves the caller, so the session reads no token.
	if env(protocol.ReportSocketEnv) != "" {
		return protocol.Caller{Agent: env("SFY_AGENT"), Task: env("SFY_TASK")}
	}
	c := identity.Folder{Home: config.Home(env)}.Resolve(identity.Claim{Agent: env("SFY_AGENT"), Token: env("SFY_TOKEN"), Session: agentCLI().Session(env)})
	c.Task = env("SFY_TASK")
	return c
}

// agentCLI returns the client of the default harness. The harness tests prove that its lookup succeeds.
func agentCLI() harness.Client {
	c, _ := harness.Lookup(harness.Default)
	return c
}

// Restricted reports whether SFY_AGENT names a session that sfy started for a task, such as worker-t4, review-t4-2 or loader-t4.
// Such a session may run only the sfy commands that its allow rules name. The lead is the one started session that is not restricted.
func Restricted(env func(string) string) bool {
	return protocol.Restricted(env("SFY_AGENT"))
}

// WithIdentity returns env with SFY_AGENT set to the caller's session name, as Agent finds it.
func WithIdentity(env func(string) string) func(string) string {
	agent := Agent(env)
	return func(key string) string {
		if key == "SFY_AGENT" {
			return agent
		}
		return env(key)
	}
}

// parse builds the request for a command line. It reads a file argument, and reads stdin for "-".
func parse(args []string, env func(string) string, stdin io.Reader) (protocol.Request, error) {
	req := protocol.Request{Caller: caller(env)}
	name, f, ok := lookup(args)
	if !ok {
		return req, &usageError{"unknown or incomplete command"}
	}
	rest := args[f.Words:]
	if f.JSON && slices.Contains(rest, "--json") {
		req.JSON = true
		rest = slices.DeleteFunc(slices.Clone(rest), func(word string) bool { return word == "--json" })
	}
	need := f.IDs
	if (f.Text || f.Verdict) && len(rest) > need {
		options := f.Flags
		// "-" reads the text from standard input for these forms.
		if f.Stdin || f.Verdict {
			options = append(slices.Clone(f.Flags), "-")
		}
		words, ok := TextWords(rest[need:], options...)
		if !ok {
			return req, &usageError{fmt.Sprintf("%q has no option %q. Put -- before a text that starts with -", name, rest[need])}
		}
		rest = append(slices.Clip(rest[:need]), words...)
	}
	if f.Verdict {
		return parseVerdict(req, name, rest, stdin)
	}
	if name == "task new" && len(rest) > 0 && rest[0] == "--factory" {
		return req, protocol.ErrTaskRelay
	}
	if len(f.Flags) > 0 && len(rest) == need+1 && slices.Contains(f.Flags, rest[need]) {
		req.Command, req.Args = name, rest[need:]
		return req, nil
	}
	more := f.Text || f.Paths
	if len(rest) < need || (!more && len(rest) != need) || (more && len(rest) < need+1) {
		return req, &usageError{fmt.Sprintf("wrong arguments for %q", name)}
	}
	req.Command = name
	if f.Stdin && rest[len(rest)-1] == "-" {
		body, err := readFile("-", stdin)
		if err != nil {
			return req, err
		}
		req.Body, rest = body, rest[:len(rest)-1]
	}
	restricted := protocol.Restricted(req.Caller.Agent)
	if f.Paths {
		if restricted {
			return req, ErrRestricted
		}
		// The sfy process runs in another folder, so it needs absolute paths.
		rest = slices.Clone(rest)
		for i := need; i < len(rest); i++ {
			path, err := filepath.Abs(rest[i])
			if err != nil {
				return req, err
			}
			rest[i] = path
		}
	}
	if f.File {
		// A worker or reviewer runs sfy outside the sandbox. A path would let it send any file it can read, so it passes text on stdin.
		if path := rest[need-1]; path != "-" && restricted {
			return req, &usageError{"workers and reviewers pass the text on standard input as -, not as a file path"}
		}
		body, err := readFile(rest[need-1], stdin)
		if err != nil {
			return req, err
		}
		req.Body = body
		rest = rest[:need-1]
	}
	if len(rest) > 0 {
		req.Args = rest
	}
	return req, nil
}

// parseVerdict reads the verdict from the words, or from standard input for "-". It never opens a path, so a reviewer cannot probe the file system.
func parseVerdict(req protocol.Request, name string, rest []string, stdin io.Reader) (protocol.Request, error) {
	if len(rest) == 0 {
		return req, &usageError{fmt.Sprintf("wrong arguments for %q", name)}
	}
	req.Command = name
	if len(rest) == 1 && rest[0] == "-" {
		body, err := io.ReadAll(stdin)
		if err != nil {
			return req, err
		}
		req.Body = string(body)
		return req, nil
	}
	req.Body = strings.Join(rest, " ")
	return req, nil
}

// lookup finds the form of a command line. A command name has one or two words.
func lookup(args []string) (string, protocol.Form, bool) {
	for words := min(len(args), 2); words > 0; words-- {
		c, ok := protocol.Lookup(strings.Join(args[:words], " "))
		if ok && c.Form != nil && c.Form.Words == words {
			return c.Name, *c.Form, true
		}
	}
	return "", protocol.Form{}, false
}

func readFile(path string, stdin io.Reader) (string, error) {
	var b []byte
	var err error
	if path == "-" {
		b, err = io.ReadAll(stdin)
	} else {
		b, err = os.ReadFile(filepath.Clean(path))
	}
	return string(b), err
}

// ErrRestricted reports that a worker or a reviewer ran a command that only the operator and the lead run.
var ErrRestricted = errors.New("a worker or a reviewer may not run this command")

// Run executes one sfy command and returns the exit code.
func Run(args []string, env func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	var code int
	var err error
	switch {
	case len(args) >= 1 && args[0] == "hook":
		code, err = runHook(args[1:], env, stdin, stdout, stderr)
	case len(args) >= 1 && (args[0] == "pause" || args[0] == "resume"):
		err = runPause(args, env, stdout, stderr)
	default:
		code, err = runCommand(args, env, stdin, stdout, stderr)
	}
	var ue *usageError
	if errors.As(err, &ue) {
		_, _ = fmt.Fprintf(stderr, "sfy: %s\n%s", ue.msg, usage)
		return exitUsage
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "sfy: %v\n", err)
		return exitFailed
	}
	return code
}

// runHook runs "sfy hook" with the words after it. A worker or a reviewer runs only the forms that its own settings hold.
func runHook(args []string, env func(string) string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if Restricted(env) && !agentCLI().OwnHook(args) {
		return exitFailed, ErrRestricted
	}
	sender := func(home string, req protocol.Request, reply func(string) string) int {
		return sendTo(home, req, env, stdout, stderr, reply)
	}
	code, err := agentCLI().RunHook(args, env, stdin, stdout, stderr, func() protocol.Caller { return caller(env) }, sender)
	var ue *harness.UsageError
	if errors.As(err, &ue) {
		return code, &usageError{ue.Msg}
	}
	return code, err
}

// runCommand runs every command except a hook.
func runCommand(args []string, env func(string) string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	req, err := parse(args, env, stdin)
	if err != nil {
		return exitFailed, err
	}
	return send(req, env, stdout, stderr, nil), nil
}

// send calls the sfy process and prints its answer. It passes the answer text through reply first, and a nil reply keeps the text.
func send(req protocol.Request, env func(string) string, stdout, stderr io.Writer, reply func(string) string) int {
	return sendTo(config.Home(env), req, env, stdout, stderr, reply)
}

// sandboxHint tells an agent how to run an sfy command outside the sandbox, which blocks the socket.
const sandboxHint = "Run the sfy command alone, with no pipe, redirection, cd, && or $( ), so it runs outside the sandbox."

// dialFailed reports whether the call failed before it reached the socket. A failure to read or decode the answer is not one.
func dialFailed(err error) bool {
	var nr *server.NotRunningError
	if errors.As(err, &nr) {
		return true
	}
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// sendTo is send for the sfy process of the factory folder home.
func sendTo(home string, req protocol.Request, env func(string) string, stdout, stderr io.Writer, reply func(string) string) int {
	reportSocket := env(protocol.ReportSocketEnv)
	ans, err := server.Call(cmp.Or(reportSocket, filepath.Join(home, "sfy.sock")), req)
	var nr *server.NotRunningError
	if errors.As(err, &nr) && req.Command == "down" {
		_, _ = fmt.Fprintln(stdout, "sfy is not running.")
		return exitOK
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "sfy: %v\n", err)
		// A hook does not run in the sandbox, so only an agent's own command gets the hint.
		// A report socket is open to the sandbox, so the hint does not help there.
		if reportSocket == "" && env("SFY_AGENT") != "" && dialFailed(err) && !strings.HasPrefix(req.Command, "hook ") {
			_, _ = fmt.Fprintln(stderr, sandboxHint)
		}
		if errors.As(err, &nr) {
			return exitNotRunning
		}
		return exitFailed
	}
	if ans.Warning != "" {
		_, _ = fmt.Fprintln(stderr, ans.Warning)
	}
	if !ans.OK {
		_, _ = fmt.Fprintln(stderr, strings.TrimRight(ans.Error, "\n"))
		// The same code as for a process that does not run tells the caller to send the request again.
		if ans.Retry {
			return exitNotRunning
		}
		return exitFailed
	}
	if req.JSON && !ans.JSON {
		_, _ = fmt.Fprintln(stderr, "sfy: the running sfy process is older than this sfy and cannot answer --json. Run sfy restart.")
		return exitFailed
	}
	text := strings.TrimRight(ans.Text, "\n")
	if reply != nil {
		text = reply(text)
	}
	// The operator may run several factories, so these two commands say which one answered.
	if !req.JSON && (req.Command == "status" || req.Command == "task list") {
		_, _ = fmt.Fprintf(stdout, "%s\n\n", config.Header(home, env))
	}
	if text != "" {
		_, _ = fmt.Fprintln(stdout, text)
	}
	return exitOK
}
