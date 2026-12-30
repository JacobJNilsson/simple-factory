package taskcheck_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/taskcheck"
)

func TestACheckGetsTheVariablesOfTheEnvFileAtItsStart(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "private", "env")
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	r := taskcheck.Runner{Ctx: context.Background(), Timeout: time.Minute, Home: home}
	// The agent's own pass_env list does not name the variable.
	spec := engine.ShellSpec{Dir: t.TempDir(), Command: `printf '%s' "$MY_TOKEN"`, PassEnv: &[]string{}}

	for _, want := range []string{"first", "second"} {
		if err := os.WriteFile(path, []byte("MY_TOKEN="+want), 0o600); err != nil {
			t.Fatal(err)
		}
		got := make(chan engine.CheckResult, 1)

		r.StartShell(spec, func(res engine.CheckResult) { got <- res })

		if res := <-got; res.Err != nil || res.Output != want {
			t.Errorf("output %q, %v, want %q", res.Output, res.Err, want)
		}
	}
}
