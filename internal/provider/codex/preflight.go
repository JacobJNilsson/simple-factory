package codex

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/session"
)

// Preflight checks that this system runs Linux and that codex is on PATH and logged in.
func (a adapter) Preflight(string) error {
	if a.goos != "linux" {
		return &session.PreflightError{Cause: session.CauseSystemUnsupported, Msg: "sfy runs Codex on Linux only. " +
			"On other systems, its sandbox cannot keep a session from the sockets of other sessions."}
	}
	if _, err := exec.LookPath("codex"); err != nil {
		return &session.PreflightError{Cause: session.CauseProgramMissing, Msg: "the codex binary is not on PATH. Install Codex, or start sfy with its folder on PATH."}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// The command exits with 1 when nobody is logged in.
	status := exec.CommandContext(ctx, "codex", "login", "status")
	// The session gets this CODEX_HOME, so the check reads the same login.
	if home := configuredHome(); home != "" {
		status.Env = append(os.Environ(), "CODEX_HOME="+home)
	}
	out, err := status.CombinedOutput()
	if err != nil {
		return &session.PreflightError{Cause: session.CauseNotLoggedIn, Msg: "codex login status failed (" + strings.TrimSpace(string(out)) + "). Run: codex login"}
	}
	return nil
}
