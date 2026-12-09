package launcher

import (
	"errors"
	"reflect"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/agentprefix"
	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/provider"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

// These tests pin which sessions start behind agent_prefix: workers and reviewers do, and the lead never does.

// withPrefix returns a Launcher over m and p that puts the words of agent_prefix in front of each agent's command.
func withPrefix(m *fakeMux, p *fakeProvider, words []string) Launcher {
	prefix := agentprefix.New(words, "/home/u")
	return WithAdapters(m, map[string]provider.Provider{"claude": p}, "claude", config.DefaultLeadStartTimeout, prefix, nil)
}

func TestWorkersAndReviewersStartBehindThePrefix(t *testing.T) {
	workerResumeGrace = 0
	for _, c := range []struct {
		name  string
		words []string
		spec  session.Spec
		want  []string
	}{
		{"worker", []string{"/usr/bin/env"}, session.Spec{Name: "worker-t1", Kind: "worker"}, []string{"/usr/bin/env", "agent", "--flag"}},
		{"reviewer", []string{"/usr/bin/env"}, session.Spec{Name: "reviewer-t1", Kind: "reviewer"}, []string{"/usr/bin/env", "agent", "--flag"}},
		{"resumed worker", []string{"/usr/bin/env"}, resumeSpec(), []string{"/usr/bin/env", "agent", "--flag"}},
		{"empty prefix", nil, session.Spec{Name: "worker-t1", Kind: "worker"}, []string{"agent", "--flag"}},
	} {
		m, p := &fakeMux{endAfterStart: map[string]bool{}}, &fakeProvider{resumable: true}

		if err := withPrefix(m, p, c.words).Start(c.spec); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}

		if !reflect.DeepEqual(m.command, c.want) {
			t.Errorf("%s: command %q, want %q", c.name, m.command, c.want)
		}
	}
}

func TestTheLeadStartsWithoutThePrefix(t *testing.T) {
	m, p := leadRig(t, provedRun)

	if err := withPrefix(m, p, []string{"/usr/bin/env"}).Start(leadSpec); err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(m.command, []string{"agent", "--flag"}) {
		t.Fatalf("command %q, want the argv without the prefix", m.command)
	}
}

func TestAFailedPrefixProbeStartsNoSession(t *testing.T) {
	m, p := &fakeMux{}, &fakeProvider{}

	err := withPrefix(m, p, []string{"/nonexistent/prefix"}).Start(session.Spec{Name: "worker-t1", Kind: "worker", Dir: "/w"})

	var bad *engine.PreflightError
	if !errors.As(err, &bad) || bad.Cause != engine.CausePrefixFailed {
		t.Fatalf("got %v, want a PreflightError with CausePrefixFailed", err)
	}
	if len(p.trusted) != 0 || len(p.specs) != 0 || len(m.starts) != 0 {
		t.Errorf("trusted %v, commands %d, starts %v, want none", p.trusted, len(p.specs), m.starts)
	}
}
