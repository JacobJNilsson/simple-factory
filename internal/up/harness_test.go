package up

import (
	"errors"
	"slices"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/launcher"
	"github.com/JacobJNilsson/simple-factory/internal/process"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/provider"
	"github.com/JacobJNilsson/simple-factory/internal/provider/harness"
	"github.com/JacobJNilsson/simple-factory/internal/session"
	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/workspace"
)

// fakeClientAdapter records the sessions that it gets a command for.
// It has only the methods that the start of a worker without a repo calls, and any other call panics.
type fakeClientAdapter struct {
	provider.Provider
	started []session.Spec
}

func (a *fakeClientAdapter) Command(s provider.Session) (provider.Command, error) {
	a.started = append(a.started, s.Spec)
	return provider.Command{Argv: []string{"other-cli"}}, nil
}

func (a *fakeClientAdapter) Preflight(string) error { return nil }

func (a *fakeClientAdapter) Trust(string) error { return nil }

func (a *fakeClientAdapter) Rules(string) map[string]string { return nil }

// clientsWithOther returns the registry with a second client, other, which cannot run a lead and whose adapter is a.
func clientsWithOther(a provider.Provider) map[string]harness.Client {
	clients := harness.Clients()
	clients["other"] = harness.Client{Adapter: func(config.Config, string, string, []string) provider.Provider { return a }}
	return clients
}

// parseWithOther returns the default process with the changes of text, where claude and other are the session harnesses.
func parseWithOther(t *testing.T, text string) process.Process {
	t.Helper()
	proc, err := process.Parse("claude", []string{"claude", "other"}, text)
	if err != nil {
		t.Fatal(err)
	}
	err = proc.Validate(nil)
	if err != nil {
		t.Fatal(err)
	}
	return proc
}

func TestAWorkerOnASecondClientStartsASessionOfItsOwn(t *testing.T) {
	other := &fakeClientAdapter{}
	clients := clientsWithOther(other)
	proc := parseWithOther(t, "[agents.worker]\nharness = \"other\"\n")
	cfg := config.Config{Provider: "claude", MaxWorkers: 1, MaxWorkersMachine: 1, Models: config.Models{Worker: "sonnet"}}
	err := checkHarnesses(cfg, proc, clients)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	// The claude adapter is nil, so a call for the worker that goes to it panics.
	adapters := map[string]provider.Provider{"claude": nil, "other": clients["other"].Adapter(cfg, home, "/bin/sfy", nil)}
	l := launcher.WithAdapters(&fakeMux{alive: map[string]bool{}}, launcher.Options{Adapters: adapters, Fallback: "claude", Home: home, Bin: "/bin/sfy"})
	e := engine.New(store.Files(home), l, nil, workspace.New(home), cfg, fixedClock{})
	e.SetProcess(proc)
	lead := protocol.Caller{Agent: protocol.Lead}
	created := e.Handle(protocol.Request{Caller: lead, Command: "task new", Body: "# Title\n\n## Description\n\nDo it.\n\n## Goal\n\nDone.\n"})

	if !created.OK {
		t.Fatal(created.Error)
	}
	err = e.Tick()
	if err != nil {
		t.Fatal(err)
	}
	if len(other.started) != 1 {
		t.Fatalf("the adapter of other got %v, want the worker", other.started)
	}
	if got := other.started[0]; got.Name != "worker-t1" || got.Harness != "other" || got.Model != "" {
		t.Errorf("session %q on harness %q with model %q, want worker-t1 on other with no model", got.Name, got.Harness, got.Model)
	}
}

func TestRepoSettingsFalseNeedsAHarnessThatCanLeaveThemOut(t *testing.T) {
	off := false
	cfg := config.Config{Provider: "claude", RepoSettings: &off}
	err := checkHarnesses(cfg, parseWithOther(t, ""), harness.Clients())
	if err != nil {
		t.Fatalf("checkHarnesses with claude only: %s", err)
	}

	err = checkHarnesses(cfg, parseWithOther(t, "[agents.worker]\nharness = \"other\"\n"), clientsWithOther(nil))

	want := `config: the harness "other" cannot run a session with repo_settings = false. Remove the key, or use only claude`
	if err == nil || err.Error() != want {
		t.Errorf("checkHarnesses = %v, want %s", err, want)
	}
}

func TestCheckHarnessesRefuses(t *testing.T) {
	withOther, claudeOnly := clientsWithOther(nil), harness.Clients()
	cases := []struct {
		name, provider, process string
		clients                 map[string]harness.Client
		want                    harnessError
	}{
		{
			"a provider whose client cannot run a lead", "other", "", withOther,
			harnessError{Key: "provider", Harness: "other", NoLead: true, Names: []string{"claude"}},
		},
		{
			"a provider with no client", "ghost", "", withOther,
			harnessError{Key: "provider", Harness: "ghost", Names: []string{"claude", "codex", "other"}},
		},
		{
			"an agent whose harness has no client", "claude", "[agents.worker]\nharness = \"other\"\n", claudeOnly,
			// The push agent copies the worker, and it comes first by name.
			harnessError{Key: "agents.push", Harness: "other", Names: []string{"claude", "codex"}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkHarnesses(config.Config{Provider: c.provider}, parseWithOther(t, c.process), c.clients)

			var got *harnessError
			ok := errors.As(err, &got)
			if !ok {
				t.Fatalf("checkHarnesses = %v, want %v", err, &c.want)
			}
			sameNames := slices.Equal(got.Names, c.want.Names)
			if got.Key != c.want.Key || got.Harness != c.want.Harness || got.NoLead != c.want.NoLead || !sameNames {
				t.Errorf("checkHarnesses = %v, want %v", err, &c.want)
			}
		})
	}
}
