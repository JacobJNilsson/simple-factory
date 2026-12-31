package codex_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/provider/codex"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

func TestPreflightAsksCodexForALogin(t *testing.T) {
	tests := []struct {
		name, script string
		want         session.PreflightCause
	}{
		{name: "logged in", script: "[ \"$*\" = 'login status' ] && [ \"$CODEX_HOME\" = /cx ]"},
		{name: "not logged in", script: "echo Not logged in >&2; exit 1", want: session.CauseNotLoggedIn},
		{name: "no codex", want: session.CauseProgramMissing},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			if tc.script != "" {
				if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\n"+tc.script+"\n"), 0o700); err != nil {
					t.Fatalf("WriteFile: %s", err)
				}
			}
			t.Setenv("PATH", bin)
			t.Setenv("CODEX_HOME", "")
			t.Setenv("SFY_CODEX_HOME", "/cx")

			err := codex.NewForOS("linux").Preflight("worker")

			var cause session.PreflightCause
			if failed := (*session.PreflightError)(nil); errors.As(err, &failed) {
				cause = failed.Cause
			}
			if cause != tc.want || (tc.want == "" && err != nil) {
				t.Errorf("Preflight: %v, want cause %q", err, tc.want)
			}
		})
	}
}

func TestPreflightRefusesMacOS(t *testing.T) {
	err := codex.NewForOS("darwin").Preflight("worker")

	var failed *session.PreflightError
	if !errors.As(err, &failed) || failed.Cause != session.CauseSystemUnsupported {
		t.Errorf("Preflight: %v, want cause %q", err, session.CauseSystemUnsupported)
	}
}
