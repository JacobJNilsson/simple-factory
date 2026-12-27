package engine_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/arrival"
	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// newNoSignEnv builds an env with a working task, whose channel delivers and can tell. No text ever arrives.
func newNoSignEnv(t *testing.T) env {
	t.Helper()
	v := newEnv(t)
	v.ch.canDeliver, v.ch.canTell = true, true
	v.seed(t, task.Working, 0)
	return v
}

// loseText passes the waits in which a delivered text becomes lost.
// Each tick counts one send or sends the text again.
func (v env) loseText(t *testing.T) {
	t.Helper()
	for range 2 * arrival.MaxSends {
		v.clock.now = v.clock.now.Add(arrival.Wait)
		v.tick(t)
	}
}

func TestALostTextTellsTheLead(t *testing.T) {
	v := newNoSignEnv(t)
	mustOK(t, v.run("lead", "", "send", "Please rebase.", "worker-t1"))
	id := v.inbox(t, "worker-t1")[0].ID

	v.loseText(t)

	got := v.inbox(t, "lead")
	want := "sfy gave a message text to worker-t1 3 times and found no sign that it arrived. Its id is " + id +
		". Run sfy status for the list. Its message waits unread in the inbox of worker-t1."
	if len(got) != 1 || got[0].From != "sfy" || got[0].Body != want {
		t.Fatalf("lead inbox %+v, want one from sfy with %q", got, want)
	}

	// The report is lost too. That tells the operator, and sfy sends the lead no report of the report.
	v.loseText(t)

	if got := v.inbox(t, "lead"); len(got) != 1 {
		t.Fatalf("lead inbox %+v", got)
	}
	if len(v.l.notified) != 1 || !strings.Contains(v.l.notified[0], "text to lead 3 times") {
		t.Fatalf("notified %q", v.l.notified)
	}
}

func TestALostTextToTheLeadNotifiesTheOperator(t *testing.T) {
	v := newNoSignEnv(t)
	mustOK(t, v.run("", "", "send", "A secret plan.", "lead"))
	id := v.inbox(t, "lead")[0].ID

	v.loseText(t)

	want := []string{"lead: sfy gave a message text to lead 3 times and found no sign that it arrived. Its id is " + id +
		". Run sfy status for the list. Its message waits unread in the inbox of lead."}
	if !slices.Equal(v.l.notified, want) {
		t.Fatalf("notified %q, want %q", v.l.notified, want)
	}
}

func TestStatusListsLostTexts(t *testing.T) {
	v := newEnv(t)
	err := v.st.SaveText(store.Text{
		ID: "0000000000000000001-000001", To: "lead", Kind: "typed", Body: "A secret plan.", State: "lost",
		Sends: 3, GivenAt: v.clock.now, LostAt: v.clock.now, Private: true,
	})
	if err != nil {
		t.Fatalf("SaveText: %s", err)
	}
	// The status lists the lost texts of the sessions that a tick saw.
	v.tick(t)

	got := v.run("", "", "status", "")

	mustOK(t, got)
	want := "\n## Texts with no sign of arrival\n\n- lead: typed 0000000000000000001-000001, 3 gives, last at " +
		v.clock.now.Local().Format("2006-01-02 15:04 MST") + "\n"
	if !strings.HasSuffix(got.Text, want) || strings.Contains(got.Text, "secret") {
		t.Fatalf("status %q, want it to end with %q", got.Text, want)
	}
}
