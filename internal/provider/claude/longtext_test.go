package claude_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/provider/claude"
)

func TestALargeTextReachesTheSessionThroughAFile(t *testing.T) {
	p, home := setup(t, bin)
	startWorker(t, p)
	folder := filepath.Join(home, "sessions", "worker-t1")
	message, role := filepath.Join(folder, "first-message.md"), filepath.Join(folder, "role.md")
	// Each character has two bytes, so a count of characters would miss the limit.
	large := strings.Repeat("å", 100*1024)
	spec := resumeSpec()
	spec.ResumePrompt = large
	session := claude.Session(p, spec)
	session.Role = large

	cmd, err := p.Command(session)
	if err != nil {
		t.Fatal(err)
	}
	// true takes the arguments of claude, so the kernel applies its own limit to them.
	if err := exec.CommandContext(context.Background(), "true", cmd.Argv[1:]...).Run(); err != nil {
		t.Fatal(err)
	}

	if got := cmd.Argv[len(cmd.Argv)-1]; !strings.Contains(got, message) {
		t.Errorf("message %q does not name %s", got, message)
	}
	if got := flagValue(t, cmd.Argv, "--append-system-prompt-file"); got != role {
		t.Errorf("role file %q, want %q", got, role)
	}
	permissions := readSettings(t, home, "worker-t1").Permissions
	for _, path := range []string{message, role} {
		b, err := os.ReadFile(path)
		if err != nil || string(b) != large {
			t.Errorf("%s holds %d bytes, %v", path, len(b), err)
		}
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("mode of %s: %v, %v", path, info, err)
		}
		if !slices.Contains(permissions.Allow, "Read(/"+path+")") || !slices.Contains(permissions.Deny, "Edit(/"+path+")") {
			t.Errorf("rules of %s: %+v", path, permissions)
		}
	}

	// A text at the limit is an argument again, and no file of the earlier start stays.
	spec.ResumePrompt = large[:100*1024]
	argv := command(t, p, spec)
	if argv[len(argv)-1] != spec.ResumePrompt || flagValue(t, argv, "--append-system-prompt") == "" {
		t.Error("a text at the limit did not stay an argument")
	}
	for _, path := range []string{message, role} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s stayed: %v", path, err)
		}
	}
}
