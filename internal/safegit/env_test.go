package safegit

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAGitCallGetsTheVariablesOfTheEnvFileAtItsStart(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "private", "env")
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	r := New(home)

	for _, want := range []string{"first", "second"} {
		if err := os.WriteFile(path, []byte("MY_TOKEN="+want), 0o600); err != nil {
			t.Fatal(err)
		}

		got, err := r.run(r.folder, Offline, nil, "-c", `alias.token=!printf %s "$MY_TOKEN"`, "token")

		if err != nil || got != want {
			t.Errorf("token %q, %v, want %q", got, err, want)
		}
	}
}
