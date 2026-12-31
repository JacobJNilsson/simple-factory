// Package provider defines the adapter that starts agent sessions for one agent CLI.
package provider

import (
	"github.com/JacobJNilsson/simple-factory/internal/arrival"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

// Session is one agent session with what the core prepared for it, before the provider builds its command.
type Session struct {
	Spec session.Spec
	// Role is the session's prompt, with the task branch of Spec in place of each <branch>.
	Role string
	// Folder is the path of the session's folder, sessions/<name> in the factory folder.
	// The folder may not exist yet, so the provider creates it when it accepts the session.
	Folder string
	// TempDir is the session's own temporary folder. It is empty for the lead, and when the launcher hands out no folders.
	TempDir string
}

// Command is how the agent CLI of one session runs. The core adds the session's token and environment to it.
type Command struct {
	// Argv runs the agent CLI in the session's working folder. It holds one element for each word, unquoted. The mux package quotes them.
	Argv []string
	// Keep names the variables of sfy's environment that the agent CLI needs in a clean session, beyond the core's list.
	// The lead's session is not clean, so Keep has no effect there.
	Keep []string
	// Env holds NAME=value entries that replace sfy's own values of those names. It is empty when the agent CLI needs none.
	Env []string
	// Drop names variables that a clean session does not get, even when pass_env or the env file names them.
	// The lead's session is not clean, so Drop has no effect there.
	Drop []string
	// ReportSocket asks for a socket of the session's own, for a sandbox that hides the sfy socket.
	// Only a session with a temporary folder can have one.
	ReportSocket bool
}

// Provider turns a session into the command that runs the agent CLI.
type Provider interface {
	// Command prepares the session's files and returns the command of the agent CLI.
	Command(s Session) (Command, error)
	// Rules returns the agent CLI's text for each slot of the built-in prompt of kind, keyed by slot name.
	// A slot that the map lacks keeps its neutral line.
	Rules(kind string) map[string]string
	// Resumes reports whether Command would resume the recorded conversation of the session in spec.
	Resumes(spec session.Spec) bool
	// Ready reports whether the session of name proved that its latest start runs, for example with a marker from a start hook.
	// Command clears that proof, so an earlier start of the name never counts.
	Ready(name string) bool
	// Deliver gives text to the running session without typing into its input line.
	// It returns false, with nothing delivered, when the provider has no such way or the running session has no delivery set up. The core then types the note.
	// A non-empty messageID names the stored message that the text carries. It stays unread until the session takes the text.
	Deliver(name, text, messageID string) (delivered bool, err error)
	// DeliverNote is Deliver for a plain note, whose id names the stored text of the note.
	DeliverNote(name, text, id string) (delivered bool, err error)
	// Stuck reports whether delivered text waits for a session that cannot take it.
	Stuck(name string) bool
	// Pending reports whether delivered text still waits for the session's hook to take it.
	Pending(name string) bool
	// CanTell reports whether the provider can tell if texts reach the model of the running session of name.
	// When it cannot, why says the reason for the log.
	CanTell(name string) (ok bool, why string)
	// Signs returns, for each id in order, what the provider knows about whether the text with that id reached the model.
	// A provider that cannot tell returns CannotTell for each id.
	Signs(name string, ids []string) []arrival.Sign
	// Drain takes the stuck text that is no stored message and returns it.
	Drain(name string) (string, error)
	// Preflight checks that a session of the given kind can start, for example that the agent CLI and its sandbox exist.
	// A failure is an *session.PreflightError, and starting the session again cannot fix it.
	Preflight(kind string) error
	// TrustWarning returns a warning when the agent CLI would stop at a trust prompt for dir, or when sfy cannot tell.
	// It returns an empty string for a trusted folder. This method never changes the CLI's config.
	TrustWarning(dir string) string
	// Trust marks dir as trusted in the agent CLI, so a session there shows no trust dialog.
	Trust(dir string) error
	// RefusedCommand reports whether the slash command name, in lower case with its slash, ends or replaces the conversation that sfy tracks.
	RefusedCommand(name string) bool
}
