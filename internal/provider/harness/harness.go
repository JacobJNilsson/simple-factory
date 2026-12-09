// Package harness is the registry of the agent CLIs that sfy has an adapter for.
// It finds each adapter and its parts by harness name.
package harness

import (
	"io"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/process"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/provider"
	"github.com/JacobJNilsson/simple-factory/internal/provider/claude"
	"github.com/JacobJNilsson/simple-factory/internal/provider/claude/hookcmd"
)

// Client holds the functions and variable prefixes that sfy uses for one agent CLI.
type Client struct {
	// Adapter returns the provider of the factory in home. The sessions' hooks run bin, and the role prompts come from layers.
	Adapter func(cfg config.Config, home, bin string, layers []string) provider.Provider
	// EnvPrefixes are the prefixes of the variables that the agent CLI reads, which the sfy process passes on to its sessions.
	EnvPrefixes []string
	// InstallHooks adds sfy's hooks, which run bin, to the user's settings of the agent CLI.
	// It returns the settings file and one line for each change, and no lines when the hooks are already there.
	InstallHooks func(env func(string) string, bin string) (path string, changes []string, err error)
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
	process.Claude: {
		Adapter:      claude.New,
		EnvPrefixes:  claude.EnvPrefixes,
		InstallHooks: installClaudeHooks,
		Session:      claude.CurrentSession,
		OwnHook:      hookcmd.Own,
		RunHook:      hookcmd.Run,
	},
}

func installClaudeHooks(env func(string) string, bin string) (string, []string, error) {
	path, err := claude.UserSettingsPath(env)
	if err != nil {
		return "", nil, err
	}
	changes, err := claude.InstallUserHooks(path, bin)
	return path, changes, err
}

// Adapters returns one adapter for each registered harness, keyed by harness name. The arguments are those of Client.Adapter.
func Adapters(cfg config.Config, home, bin string, layers []string) map[string]provider.Provider {
	adapters := make(map[string]provider.Provider, len(clients))
	for name, c := range clients {
		adapters[name] = c.Adapter(cfg, home, bin, layers)
	}
	return adapters
}

// Lookup returns the client of the named harness. It reports false for a name with no adapter.
func Lookup(name string) (Client, bool) {
	c, ok := clients[name]
	return c, ok
}
