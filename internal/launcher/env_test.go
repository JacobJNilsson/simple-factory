package launcher

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/envrun/envruntest"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

// writeEnvFile writes the private env file of the factory folder home with the given mode.
func writeEnvFile(t *testing.T, home, text string, mode os.FileMode) {
	t.Helper()
	path := filepath.Join(home, "private", "env")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

func TestEverySessionGetsTheVariablesOfTheEnvFile(t *testing.T) {
	t.Setenv("MY_TOKEN", "inherited")
	o := testOptions(t, &fakeProvider{}, nil)
	o.PassEnv = []string{"MY_TOKEN"}
	writeEnvFile(t, o.Home, "MY_TOKEN=from-file\n", 0o600)

	for _, spec := range []session.Spec{workerSpec(), reviewerSpec(), leadSpec} {
		c := envruntest.Parse(t, argvOf(t, o, spec))

		got := slices.DeleteFunc(c.Env, func(e string) bool { return !strings.HasPrefix(e, "MY_TOKEN=") })
		if want := []string{"MY_TOKEN=from-file"}; !slices.Equal(got, want) {
			t.Errorf("%s env holds %q, want %q", spec.Kind, got, want)
		}
	}
}

func TestARefusedEnvFileStopsNoStart(t *testing.T) {
	o := testOptions(t, &fakeProvider{}, nil)
	writeEnvFile(t, o.Home, "MY_TOKEN=x\n", 0o644)

	c := envruntest.Parse(t, argvOf(t, o, workerSpec()))

	if slices.Contains(c.Env, "MY_TOKEN=x") {
		t.Errorf("env holds the variable of a refused file: %q", c.Env)
	}
}
