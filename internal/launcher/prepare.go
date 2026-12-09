package launcher

import (
	"path/filepath"
	"strings"

	"github.com/JacobJNilsson/simple-factory/internal/identity"
	"github.com/JacobJNilsson/simple-factory/internal/prompts"
	"github.com/JacobJNilsson/simple-factory/internal/provider"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

// prepare reads the session's role prompt, gets p's command for the session and issues the session's token.
// It reads the prompt first, so a missing prompt leaves no session file behind.
func (l launcher) prepare(p provider.Provider, spec session.Spec) ([]string, error) {
	role, err := l.role(spec)
	if err != nil {
		return nil, err
	}
	// The worker prompt names the branch as <branch>, and the workspace decides its name.
	if spec.Branch != "" {
		role = strings.ReplaceAll(role, "<branch>", spec.Branch)
	}
	cmd, err := p.Command(provider.Session{Spec: spec, Role: role, Folder: filepath.Join(l.Home, "sessions", spec.Name)})
	if err != nil {
		return nil, err
	}
	// The token stays in its file, because every child of the session sees the environment and may print it.
	if _, err := (identity.Folder{Home: l.Home}).Issue(spec.Name); err != nil {
		return nil, err
	}
	return cmd.Argv, nil
}

// role returns the prompt of a session. A spec with a Role takes that prompt, and its RepoRole part for a task with a repo.
func (l launcher) role(spec session.Spec) (string, error) {
	if spec.Role == "" {
		return prompts.Role(spec.Kind, l.Layers, spec.HasRepo)
	}
	base, err := prompts.For(spec.Role, l.Layers)
	if err != nil || !spec.HasRepo || spec.RepoRole == "" {
		return base, err
	}
	part, err := prompts.For(spec.RepoRole, l.Layers)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(base, "\n") + "\n\n" + part, nil
}
