package process_test

import (
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/process"
)

func TestParseSession(t *testing.T) {
	custom := load(t, "[agents.worker]\nsession_name = \"build\"\n")
	cases := []struct {
		name string
		p    process.Process
		in   string
		want process.Session
		ok   bool
	}{
		{"worker", process.Default(), "worker-t4", process.Session{Owner: "worker", Task: "t4"}, true},
		{"reviewer with a round", process.Default(), "review-t4-2", process.Session{Owner: "reviewer", Task: "t4", Round: 2, Reviewer: true}, true},
		{"custom session name", custom, "build-t7", process.Session{Owner: "worker", Task: "t7"}, true},
		{"old name under a custom session name", custom, "worker-t7", process.Session{}, false},
		{"unknown name", process.Default(), "scout-t4", process.Session{}, false},
		{"round on a session that takes none", process.Default(), "worker-t4-2", process.Session{}, false},
		{"missing round on a round session", process.Default(), "review-t4", process.Session{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := c.p.ParseSession(c.in)
			if got != c.want || ok != c.ok {
				t.Errorf("ParseSession(%q) = %+v, %v, want %+v, %v", c.in, got, ok, c.want, c.ok)
			}
		})
	}
}
