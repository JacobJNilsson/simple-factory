// Package session holds the spec of an agent session and why a session cannot start.
package session

// Spec describes an agent session to start. Kind is "lead", "worker" or "reviewer".
type Spec struct {
	Name, Kind, Task, Dir, Model, Prompt string
	// TrustDir is the folder that the agent CLI trusts for the session: the repo folder of a task with a repo, and Dir otherwise.
	TrustDir string
	// Harness names the launcher's adapter for the session. An empty harness means the launcher's default.
	Harness string
	// Protected lists the paths that a worker or reviewer must not edit. It is empty for the lead.
	Protected []string
	// UnsandboxedCommands lists the command patterns of the task that run outside the sandbox without a prompt. It is empty for the lead.
	UnsandboxedCommands []string
	// HasRepo reports that the task names a repo, so a worker gets the repo part of its prompt.
	HasRepo bool
	// Branch is the git branch of the task. It is empty for a task with no repo.
	Branch string
	// PushBranch is the branch that the session may push outside the sandbox. It is empty for a session that sfy has not asked to push.
	PushBranch string
	// ResumePrompt is the first message of any session whose recorded conversation the provider resumes.
	ResumePrompt string
	// Resume continues the recorded conversation of a worker or a reviewer. The start then fails rather than begin a new conversation.
	Resume bool
	// Fresh makes the provider start a new conversation, even when it recorded one.
	Fresh bool
	// TaskFile is the absolute path of the task's task.md. It is set for workers and reviewers and empty for the lead.
	TaskFile string
	// SharedDir is the absolute path of the folder for the files that the lead shared with the task, which may not exist.
	// It is set for workers and reviewers and empty for the lead.
	SharedDir string
	// Agent names the process agent that owns the session. Its session_rules and session_settings apply. An empty name means the Kind.
	Agent string
	// Role and RepoRole name the prompt of the session and the prompt part for a task with a repo. An empty Role means the prompt of the Kind.
	Role, RepoRole string
	// ReadOnly denies the edit tools, for an agent whose permissions set edit to false.
	ReadOnly bool
	// Unsandboxed runs the session outside the sandbox, for an agent whose permissions set sandbox to false.
	Unsandboxed bool
	// AllowWrite, DenyRead and PassEnv replace the factory's list of that name when they are not nil.
	AllowWrite, DenyRead, PassEnv *[]string
	// GitWrite lists the git folders that a commit in the task's worktree writes.
	// It is empty for the lead, a reviewer, a task with no repo and a worktree that fails sfy's git check.
	GitWrite []string
	// Allow and ExcludedCommands come from the permissions of Agent, and they follow the rules of its session_rules table.
	// They are empty for the lead and for an agent that sets none.
	Allow, ExcludedCommands []string
}
