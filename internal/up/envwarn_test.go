package up

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/session"
	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/workspace"
)

// refusedEnvFactory returns a factory whose env file has mode 0644, and whose sessions start without a real program.
// Its multiplexer has no notify template, which is optional and only alerts the operator.
func refusedEnvFactory(t *testing.T) (env func(string) string, home, envFile string) {
	t.Helper()
	userHome := t.TempDir()
	home = filepath.Join(userHome, ".sfy")
	env = func(k string) string { return map[string]string{"HOME": userHome, "SFY_HOME": home}[k] }
	// Fakes of the programs that a worker start looks for keep the test independent of the machine.
	bin := t.TempDir()
	for _, name := range []string{"claude", "bwrap", "socat"} {
		writeTestFile(t, filepath.Join(bin, name), "#!/bin/sh\nexit 0\n")
		if err := os.Chmod(filepath.Join(bin, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", userHome)
	writeTestFile(t, filepath.Join(home, "config.toml"), "multiplexer = \"probe\"\n[multiplexers.probe]\nstart = \"true\"\nsend = \"true\"\nalive = \"true\"\nstop = \"true\"\n")
	envFile = filepath.Join(home, config.PrivateFolder, "env")
	writeTestFile(t, envFile, "")
	if err := os.Chmod(envFile, 0o644); err != nil {
		t.Fatal(err)
	}
	return env, home, envFile
}

func TestTheLeadGetsOneMessageForEachChangeOfARefusedEnvFile(t *testing.T) {
	env, home, envFile := refusedEnvFactory(t)
	p, err := newParts(env)
	if err != nil {
		t.Fatalf("newParts: %s", err)
	}
	eng := newEngine(p, workspace.NewPrefixed(home, ""))
	spec := session.Spec{Name: "worker-t1", Kind: "worker", Dir: t.TempDir(), TrustDir: t.TempDir(), TaskFile: filepath.Join(home, "task.md")}
	startTwiceAndTick := func() []store.Message {
		for range 2 {
			if err := p.launcher.Start(spec); err != nil {
				t.Fatalf("Start: %s", err)
			}
		}
		if err := eng.Tick(); err != nil {
			t.Fatalf("Tick: %s", err)
		}
		unread, err := store.Files(home).Unread(protocol.Lead)
		if err != nil {
			t.Fatalf("Unread: %s", err)
		}
		return unread
	}

	first := startTwiceAndTick()
	if err := os.Chtimes(envFile, time.Time{}, time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	second := startTwiceAndTick()

	if len(first) != 1 || first[0].From != "sfy" || !strings.Contains(first[0].Body, "mode 0600") {
		t.Errorf("unread after the first two starts: %+v, want one message from sfy about the mode", first)
	}
	if len(second) != 2 {
		t.Errorf("unread after a change of the file: %+v, want one more message", second)
	}
	log, err := os.ReadFile(filepath.Join(home, logName))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(log), "sfy ignores the env file"); got != 2 {
		t.Errorf("the log holds the refusal %d times:\n%s", got, log)
	}
}
