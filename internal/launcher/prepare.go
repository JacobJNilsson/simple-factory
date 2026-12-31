package launcher

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/JacobJNilsson/simple-factory/internal/envrun"
	"github.com/JacobJNilsson/simple-factory/internal/factoryenv"
	"github.com/JacobJNilsson/simple-factory/internal/identity"
	"github.com/JacobJNilsson/simple-factory/internal/prompts"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/provider"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

// prepare returns the argv that runs spec: p's command behind sfy run, with the session's environment in a file.
// It also issues the session's token. It reads the role prompt first, so a missing prompt leaves no session file behind.
func (l launcher) prepare(p provider.Provider, spec session.Spec) ([]string, error) {
	role, err := l.role(p.Rules, spec)
	if err != nil {
		return nil, err
	}
	// The worker prompt names the branch as <branch>, and the workspace decides its name.
	if spec.Branch != "" {
		role = strings.ReplaceAll(role, "<branch>", spec.Branch)
	}
	folder := filepath.Join(l.Home, "sessions", spec.Name)
	tempDir, err := l.tempDir(spec)
	if err != nil {
		return nil, err
	}
	cmd, err := p.Command(provider.Session{Spec: spec, Role: role, Folder: folder, TempDir: tempDir})
	if err != nil {
		return nil, err
	}
	// The token stays in its file, because every child of the session sees the environment and may print it.
	if _, err := (identity.Folder{Home: l.Home}).Issue(spec.Name); err != nil {
		return nil, err
	}
	env, err := l.sfyEnv(spec, tempDir, cmd.ReportSocket)
	if err != nil {
		return nil, err
	}
	clean := spec.Kind != "lead"
	if clean {
		passEnv := l.PassEnv
		if spec.PassEnv != nil {
			passEnv = *spec.PassEnv
		}
		env = append(env, inherited(slices.Concat(passEnv, cmd.Keep))...)
	}
	env = envrun.Overlay(envrun.Overlay(env, l.fileEnv()), cmd.Env)
	env = slices.DeleteFunc(env, func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.Contains(cmd.Drop, name)
	})
	// sfy run keeps the values out of argv, and the process becomes the agent CLI itself after the exec.
	// Its record of that process lets the CLI read the token file from inside the session.
	return envrun.Wrap(folder, env, clean, true, l.Bin, cmd.Argv)
}

// sfyEnv returns the variables that tell the session and its sfy commands who and where they are.
// With reportSocket, it also opens the report socket of the session in tempDir.
func (l launcher) sfyEnv(spec session.Spec, tempDir string, reportSocket bool) ([]string, error) {
	env := []string{"SFY_AGENT=" + spec.Name}
	if spec.Task != "" {
		env = append(env, "SFY_TASK="+spec.Task)
	}
	env = append(env,
		"SFY_HOME="+l.Home,
		"PATH="+filepath.Dir(l.Bin)+string(os.PathListSeparator)+os.Getenv("PATH"),
	)
	if !reportSocket {
		return env, nil
	}
	if tempDir == "" || l.Reports == nil {
		return nil, fmt.Errorf("session %s cannot have a report socket", spec.Name)
	}
	socket, err := l.Reports.Listen(spec, tempDir)
	if err != nil {
		return nil, err
	}
	return append(env, protocol.ReportSocketEnv+"="+socket), nil
}

// fileEnv returns the entries of the factory's env file. A refused file gives none, so it stops no start.
func (l launcher) fileEnv() []string {
	entries, err := factoryenv.Read(l.Home)
	if err != nil && l.Warn != nil {
		l.Warn("sfy ignores the env file of the factory, so sessions get none of its variables: " + err.Error())
	}
	return entries
}

// tempDir returns the session's own temporary folder. It returns "" for the lead, which keeps the operator's, and when l hands out none.
func (l launcher) tempDir(spec session.Spec) (string, error) {
	if spec.Kind == "lead" || l.TempDirs == nil {
		return "", nil
	}
	return l.TempDirs.For(spec.Name)
}

// inherited returns the entries of sfy's environment that a clean worker or reviewer keeps: the basic shell variables and extra.
// SSH_AUTH_SOCK stays because git commands of the session, such as a fetch, may use SSH.
func inherited(extra []string) []string {
	names := append([]string{"HOME", "USER", "LOGNAME", "SHELL", "TERM", "LANG", "TMPDIR", "SSH_AUTH_SOCK"}, extra...)
	var out []string
	seen := map[string]bool{}
	for _, e := range os.Environ() {
		k, _, _ := strings.Cut(e, "=")
		if seen[k] || k == "PATH" || strings.HasPrefix(k, "SFY_") {
			continue
		}
		if slices.Contains(names, k) || strings.HasPrefix(k, "LC_") {
			seen[k] = true
			out = append(out, e)
		}
	}
	return out
}

// role returns the prompt of a session. A spec with a Role takes that prompt, and its RepoRole part for a task with a repo.
func (l launcher) role(rules prompts.Rules, spec session.Spec) (string, error) {
	if spec.Kind == "lead" {
		return rules.Lead(l.Layers, l.QuickList)
	}
	if spec.Role == "" {
		return rules.Role(spec.Kind, l.Layers, spec.HasRepo)
	}
	base, err := rules.For(spec.Role, l.Layers)
	if err != nil || !spec.HasRepo || spec.RepoRole == "" {
		return base, err
	}
	part, err := rules.For(spec.RepoRole, l.Layers)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(base, "\n") + "\n\n" + part, nil
}
