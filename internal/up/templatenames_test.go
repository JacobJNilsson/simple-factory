package up

import (
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/process"
)

func TestTemplateNames(t *testing.T) {
	cases := []struct {
		name, prefix, session, agent, kind string
	}{
		{"lead", "", "lead", "lead", "lead"},
		{"old lead name", "", "main", "main", "lead"},
		{"process", "", "sfy", "sfy", "process"},
		{"worker", "", "worker-t1", "worker-t1", "worker"},
		{"reviewer", "", "review-t1-2", "review-t1-2", "reviewer"},
		{"prefixed lead", "web-", "web-lead", "lead", "lead"},
		{"prefixed process", "web-", "web-sfy", "sfy", "process"},
		{"prefixed worker", "web-", "web-worker-t1", "worker-t1", "worker"},
		{"recorded address", "web-", "%3", "lead", "lead"},
		{"recorded address in the default factory", "", "%3", "lead", "lead"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			agent, kind := templateNames(c.prefix, process.Default()).Agent(c.session)
			if agent != c.agent || kind != c.kind {
				t.Errorf("got %q, %q, want %q, %q", agent, kind, c.agent, c.kind)
			}
		})
	}
}

func TestTemplateNamesFactory(t *testing.T) {
	for prefix, want := range map[string]string{"": "default", "web-": "web", "my-app-": "my-app"} {
		if got := templateNames(prefix, process.Process{}).Factory; got != want {
			t.Errorf("prefix %q: got %q, want %q", prefix, got, want)
		}
	}
}
