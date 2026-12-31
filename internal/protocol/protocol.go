// Package protocol defines the socket commands, and the request and answer that the CLI and the sfy process exchange.
package protocol

import "errors"

// ReportSocketEnv names the variable that holds the path of a session's report socket.
// The CLI of a session with the variable dials that socket and sends no token.
const ReportSocketEnv = "SFY_REPORT_SOCKET"

// The sfy process does not get TMUX_TMPDIR and CODEX_HOME of the shell that starts it, unless pass_env names them.
// It gets their values under these names, so an adapter can hide the folders without a change to its own tmux calls.
const (
	TmuxTempDirEnv = "SFY_TMUX_TMPDIR"
	CodexHomeEnv   = "SFY_CODEX_HOME"
)

// Caller identifies who runs a command.
type Caller struct {
	// Agent is the session name, and empty for the operator and for outside programs.
	Agent string
	// Task is the task id for workers and reviewers.
	Task string
	// Token is the secret of the session that runs the command. The operator has none.
	Token string
	// Factory names the factory of a caller that another factory's sfy process relays. It is empty for a caller of this factory.
	Factory string
}

// Features returns the names of the features of this binary, in a fixed order.
// A name keeps its meaning and is never reused, so an outside program tests for a name and never compares releases.
func Features() []string {
	return []string{"bases", "factory-folder-exact", "lead-start-proof", "factories-json", "config-json", "task-show-json", "template-agent", "lead-type", "task-claim", "up-with", "config-harnesses"}
}

// Build describes one sfy build, as the running process or the binary reports it.
type Build struct {
	// Release is the text of sfy --version, and is empty for a process that is too old to answer.
	Release string `json:"release"`
	// Features holds the names that Features returns, and is empty for a process that is too old to answer.
	Features []string `json:"features"`
}

// FeaturesCommand is the request that asks a process for its release and its features.
// The server answers it before the engine, so the engine has no handler for it.
const FeaturesCommand = "features"

// PauseProbeCommand is the request that sfy pause sends to learn whether a process reads every pause file.
// The server answers it before the engine, and an older process refuses it.
const PauseProbeCommand = "pause probe"

// NoDefinitionChange is the line of a restart note that says that the definition of the factory did not change.
const NoDefinitionChange = "The definition did not change since the last start."

// RelayCommand is the request that one factory's sfy process sends to another, to pass on a message of its lead.
const RelayCommand = "relay"

// RelayTaskCommand asks another factory to create a task. The sfy process of an older release sends it, and gets ErrTaskRelay.
const RelayTaskCommand = "relay task"

// ErrTaskRelay refuses a task for another factory, because only that factory's lead writes its tasks.
var ErrTaskRelay = errors.New("a lead creates no task in another factory. Run: sfy send <factory>/lead <text>")

// Request is one command from the CLI.
type Request struct {
	Caller Caller
	// Command is the words after sfy, for example "task new" or "report done".
	Command string
	Args    []string
	// Body carries file contents and long text.
	Body string
	// ShellCommand is the command line of the tool call that a permission report names, and empty for a call with none.
	ShellCommand string
	// JSON is true when the caller wants a JSON document in the answer's Text.
	JSON bool
}

// Answer is the result of a command.
type Answer struct {
	OK    bool
	Text  string
	Error string
	// Warning is one line for stderr, such as a note that the request used an old name. The command still succeeds or fails as before.
	Warning string
	// JSON is true when Text holds one JSON document.
	JSON bool
	// Retry is true when the command failed and changed nothing, so the caller sends it again later.
	Retry bool
}

// Unmarked is the argument of "hook permission" that says the hook could not set the dialog marker.
const Unmarked = "unmarked"

// Lead is the session name of the agent that leads a factory.
const Lead = "lead"

// OldLead is the name that the lead had before. sfy reads it as Lead until a later release removes it.
const OldLead = "main"

// AgentName returns name with the old name of the lead read as Lead. Every other name stays as it is.
func AgentName(name string) string {
	if name == OldLead {
		return Lead
	}
	return name
}

// Restricted reports whether agent names a session that sfy started for a task, such as worker-t4 or review-t4-2.
// The lead and a caller without a name, such as the operator, are not restricted.
func Restricted(agent string) bool {
	return agent != "" && AgentName(agent) != Lead
}

// OldLeadWarning is the warning for a command that names the lead by its old name.
const OldLeadWarning = "sfy: main is now lead. Run: sfy send lead <text>."
