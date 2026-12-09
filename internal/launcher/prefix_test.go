package launcher

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/agentprefix"
	"github.com/JacobJNilsson/simple-factory/internal/envrun/envruntest"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

// These tests pin which sessions start behind agent_prefix: workers and reviewers do, and the lead never does.

// withPrefix returns a Launcher over m and p that puts the words of agent_prefix in front of each agent's command.
func withPrefix(t *testing.T, m *fakeMux, p *fakeProvider, words []string) Launcher {
	t.Helper()
	o := testOptions(t, p, nil)
	o.Prefix = agentprefix.New(words, "/home/u")
	return WithAdapters(m, o)
}

func TestWorkersAndReviewersStartBehindThePrefix(t *testing.T) {
	workerResumeGrace = 0
	for _, c := range []struct {
		name  string
		words []string
		spec  session.Spec
	}{
		{"worker", []string{"/usr/bin/env"}, session.Spec{Name: "worker-t1", Kind: "worker"}},
		{"reviewer", []string{"/usr/bin/env"}, session.Spec{Name: "reviewer-t1", Kind: "reviewer"}},
		{"resumed worker", []string{"/usr/bin/env"}, resumeSpec()},
		{"empty prefix", nil, session.Spec{Name: "worker-t1", Kind: "worker"}},
	} {
		m, p := &fakeMux{endAfterStart: map[string]bool{}}, &fakeProvider{resumable: true}

		if err := withPrefix(t, m, p, c.words).Start(c.spec); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}

		if len(m.command) < len(c.words) || !slices.Equal(m.command[:len(c.words)], c.words) {
			t.Fatalf("%s: command %q, want it to start with %q", c.name, m.command, c.words)
		}
		if cmd := envruntest.Parse(t, m.command[len(c.words):]).Cmd; !reflect.DeepEqual(cmd, []string{"agent", "--flag"}) {
			t.Errorf("%s: command %q behind the prefix", c.name, cmd)
		}
	}
}

func TestTheLeadStartsWithoutThePrefix(t *testing.T) {
	m, p := leadRig(t, provedRun)

	if err := withPrefix(t, m, p, []string{"/usr/bin/env"}).Start(leadSpec); err != nil {
		t.Fatal(err)
	}

	if cmd := envruntest.Parse(t, m.command).Cmd; !reflect.DeepEqual(cmd, []string{"agent", "--flag"}) {
		t.Fatalf("command %q, want the argv without the prefix", m.command)
	}
}

func TestAFailedPrefixProbeStartsNoSession(t *testing.T) {
	m, p := &fakeMux{}, &fakeProvider{}

	err := withPrefix(t, m, p, []string{"/nonexistent/prefix"}).Start(session.Spec{Name: "worker-t1", Kind: "worker", Dir: "/w"})

	var bad *session.PreflightError
	if !errors.As(err, &bad) || bad.Cause != session.CausePrefixFailed {
		t.Fatalf("got %v, want a PreflightError with CausePrefixFailed", err)
	}
	if len(p.trusted) != 0 || len(p.specs) != 0 || len(m.starts) != 0 {
		t.Errorf("trusted %v, commands %d, starts %v, want none", p.trusted, len(p.specs), m.starts)
	}
}
