package engine_test

import (
	"slices"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/task"
)

func TestTheTextThatAHookTookIsTypedWhenNoTurnStarts(t *testing.T) {
	cases := []struct{ agent, taskID string }{
		{"worker-t1", "t1"},
		{"lead", ""},
	}
	for _, c := range cases {
		t.Run(c.agent, func(t *testing.T) {
			v := newEnv(t)
			v.seed(t, task.Working, 0)
			// The take of the lead is typed only once a report showed that no dialog is open.
			mustOK(t, v.run(c.agent, c.taskID, "hook idle", ""))
			mustOK(t, v.run(c.agent, c.taskID, "hook took", "From operator:\nPlease rebase."))

			v.clock.now = v.clock.now.Add(time.Minute)
			v.tick(t)

			if want := []string{c.agent + ": From operator:\nPlease rebase."}; !slices.Equal(v.l.sent, want) {
				t.Fatalf("typed %q, want %q", v.l.sent, want)
			}
		})
	}
}
