// Package harness finds, by harness name, the parts of an agent CLI's adapter that the sfy command line runs.
package harness

import (
	"io"

	"github.com/JacobJNilsson/simple-factory/internal/process"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/provider/claude"
	"github.com/JacobJNilsson/simple-factory/internal/provider/claude/hookcmd"
)

// Client holds the parts of one agent CLI's adapter that the sfy command line calls.
type Client struct {
	// Session returns the id of the agent session that runs the calling process, or "" outside a session.
	Session func(env func(string) string) string
	// OwnHook reports whether args, the words after "hook", are a form that a started session's own hooks run.
	OwnHook func(args []string) bool
	// RunHook runs one hook command and returns its exit code.
	RunHook func(args []string, env func(string) string, stdin io.Reader, stdout, stderr io.Writer, caller func() protocol.Caller, send hookcmd.Sender) (int, error)
}

// UsageError is a hook command line that matches no form.
type UsageError = hookcmd.UsageError

// Default is the harness of the hooks that the command line runs.
const Default = process.Claude

var clients = map[string]Client{
	process.Claude: {Session: claude.CurrentSession, OwnHook: hookcmd.Own, RunHook: hookcmd.Run},
}

// Lookup returns the client of the named harness. It reports false for a name with no adapter.
func Lookup(name string) (Client, bool) {
	c, ok := clients[name]
	return c, ok
}
