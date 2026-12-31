package session

// PreflightCause names why a session cannot start.
type PreflightCause string

// The causes that a provider reports.
const (
	// CauseProgramMissing means the provider program is not found.
	CauseProgramMissing PreflightCause = "program-missing"
	// CauseToolsMissing means a tool that the sandbox needs is not installed.
	CauseToolsMissing PreflightCause = "tools-missing"
	// CauseSandboxBlocked means the sandbox tools exist but the system blocks them.
	CauseSandboxBlocked PreflightCause = "sandbox-blocked"
	// CausePrefixFailed means agent_prefix cannot run a command, or does not keep the command's process id.
	CausePrefixFailed PreflightCause = "prefix-failed"
	// CauseWorkspaceMismatch means the git link of a task's workspace does not lead into the task's repo.
	CauseWorkspaceMismatch PreflightCause = "workspace-mismatch"
	// CauseNotLoggedIn means the provider program reports no login.
	CauseNotLoggedIn PreflightCause = "not-logged-in"
	// CauseSystemUnsupported means the provider cannot run sessions on this operating system.
	CauseSystemUnsupported PreflightCause = "system-unsupported"
)

// PreflightError says that a session cannot start until the operator fixes the machine.
// Cause names the kind of failure. Msg names the cause and the fix in words.
type PreflightError struct {
	Cause PreflightCause
	Msg   string
}

func (e *PreflightError) Error() string { return "session cannot start: " + e.Msg }
