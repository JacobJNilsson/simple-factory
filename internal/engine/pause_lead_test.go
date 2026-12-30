package engine_test

// These tests check that only the operator's words reach the lead of a paused factory.

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/drop"
	"github.com/JacobJNilsson/simple-factory/internal/identity"
	"github.com/JacobJNilsson/simple-factory/internal/session"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// pausedLead returns an env with drops and lead waking, whose factory is paused and whose lead has the note of the pause.
// The channel of the env takes each text, so given shows every text to the lead.
func pausedLead(t *testing.T) leadEnv {
	t.Helper()
	v := goneLead(t, true, true)
	v.l.dead = nil
	v.ch.canDeliver = true
	v.pausable()
	f := drop.Folder{Home: v.home}
	if err := f.Prepare(); err != nil {
		t.Fatal(err)
	}
	v.e.SetDrops(f)
	v.setPause(t, true)
	v.tick(t)
	// The lead reads the note of the pause, so sfy sends it no more.
	mustOK(t, v.run("lead", "", "inbox", ""))
	mustOK(t, v.run("lead", "", "hook turn-ended", ""))
	v.ch.delivered, v.l.sent = nil, nil
	return v
}

// waitAndTick ticks now and after the time after which sfy sends a text again.
func (v leadEnv) waitAndTick(t *testing.T) {
	t.Helper()
	v.tick(t)
	v.clock.now = v.clock.now.Add(10 * time.Minute)
	v.tick(t)
	v.startLead()
}

func TestAPausedLeadHearsNothingFromSfy(t *testing.T) {
	for name, send := range map[string]func(t *testing.T, v leadEnv){
		"a dropped message": func(t *testing.T, v leadEnv) {
			v.dropFile(t, "a", "To: lead\nFrom: alerts\nId: 1\n\nDisk is full.\n")
		},
		"a dropped task": func(t *testing.T, v leadEnv) { v.dropFile(t, "a", dropTask) },
		"a new task from a program": func(t *testing.T, v leadEnv) {
			mustOK(t, v.run("", "", "task new", taskFile))
		},
		"a message from another factory": func(t *testing.T, v leadEnv) {
			sender := newEnv(t)
			sender.e.SetAuth(identity.Folder{Home: sender.home})
			homes := map[string]string{"a": sender.home, "b": v.home}
			engines := map[string]env{"b": v.env}
			v.e.SetFactories(fakeMachine{self: "b", homes: homes, engines: engines})
			sender.e.SetFactories(fakeMachine{self: "a", homes: homes, engines: engines})

			a := sendAs(sender, "lead", issue(t, sender, "lead"), "b/lead", "Are you there?")

			mustOK(t, a)
			if want := "Factory b is paused. Its lead gets the message after the resume."; a.Text != want {
				t.Fatalf("answer %q, want %q", a.Text, want)
			}
		},
		"a blocked report": func(t *testing.T, v leadEnv) {
			v.seed(t, task.Working, 0)
			mustOK(t, v.run("worker-t1", "t1", "report blocked", "Which branch?"))
		},
		"an approval": func(t *testing.T, v leadEnv) {
			v.seed(t, task.Review, 1)
			mustOK(t, v.run("review-t1-1", "t1", "verdict pass", "Good."))
		},
	} {
		for lead, dead := range map[string]bool{"a waiting lead": false, "a closed lead": true} {
			t.Run(name+" to "+lead, func(t *testing.T) {
				v := pausedLead(t)
				v.l.dead = map[string]bool{"lead": dead}
				before := len(v.inbox(t, "lead"))

				send(t, v)
				v.waitAndTick(t)

				started := slices.ContainsFunc(v.l.started, func(s session.Spec) bool { return s.Name == "lead" })
				got := v.given("lead")
				if len(got) != 0 || started {
					t.Fatalf("the lead got %q, woken %t", got, started)
				}
				unread := len(v.inbox(t, "lead"))
				if unread != before+1 {
					t.Fatalf("%d unread messages, want %d", unread, before+1)
				}
			})
		}
	}
}

func TestTheWordsOfTheOperatorReachThePausedLeadAlone(t *testing.T) {
	v := pausedLead(t)
	mustOK(t, v.run("", "", "task new", taskFile))

	mustOK(t, v.run("", "", "send", "Status?", "lead"))

	got := v.given("lead")
	if len(got) != 1 || !strings.Contains(got[0], "Status?") || strings.Contains(got[0], "New task") {
		t.Fatalf("after sfy send the lead got %q", got)
	}

	mustOK(t, v.run("lead", "", "hook turn-ended", ""))
	v.ch.delivered, v.l.sent = nil, nil
	mustOK(t, v.run("", "", "lead type", "Web: hello"))

	got = v.given("lead")
	if len(got) != 1 || !strings.HasPrefix(got[0], "lead: Web: hello\n[sfy-id ") {
		t.Fatalf("after sfy lead type the lead got %q", got)
	}

	// The unread message of the operator does not let a later message wake the lead.
	v.tick(t)
	v.l.dead = map[string]bool{"lead": true}
	mustOK(t, v.run("", "", "task new", taskFile))
	v.tick(t)
	v.startLead()

	if len(v.l.started) != 0 {
		t.Fatalf("woke %+v", v.l.started)
	}
}

// A woken lead runs sfy inbox, which must not give it the alerts that wait.
func TestAWokenPausedLeadReadsTheOperatorBeforeTheAlerts(t *testing.T) {
	// Without signs of arrival a printed message counts as read, and with them it stays unread until its sign.
	for name, c := range map[string]struct {
		canTell bool
		unread  int
	}{"no signs of arrival": {unread: 0}, "signs of arrival": {canTell: true, unread: 3}} {
		t.Run(name, func(t *testing.T) {
			v := pausedLead(t)
			v.ch.canTell = c.canTell
			v.l.dead = map[string]bool{"lead": true}
			v.dropFile(t, "a", "To: lead\nFrom: alerts\nId: 1\n\nDisk is full.\n")
			v.dropFile(t, "b", "To: lead\nFrom: alerts\nId: 2\n\nMemory is full.\n")
			v.tick(t)
			mustOK(t, v.run("", "", "send", "Status?", "lead"))
			v.tick(t)
			v.startLead()
			if len(v.l.started) != 1 {
				t.Fatalf("started %+v, want the lead", v.l.started)
			}

			first := v.run("lead", "", "inbox", "")

			mustOK(t, first)
			const kept = "2 other messages wait until the pause ends. Read them now only when the operator asks: run sfy inbox again."
			if !strings.Contains(first.Text, "Status?") || strings.Contains(first.Text, "is full") || !strings.HasSuffix(first.Text, kept+"\n") {
				t.Fatalf("first inbox %q", first.Text)
			}
			unread := len(v.bodies(t, "lead", "is full"))
			if unread != 2 {
				t.Fatalf("%d alerts are unread, want 2", unread)
			}

			second := v.run("lead", "", "inbox", "")

			mustOK(t, second)
			if !strings.Contains(second.Text, "Disk is full.") || !strings.Contains(second.Text, "Memory is full.") || strings.Contains(second.Text, "wait until") {
				t.Fatalf("second inbox %q", second.Text)
			}
			v.setPause(t, false)
			v.tick(t)
			summary := v.bodies(t, "lead", "The pause of the factory has ended")
			want := fmt.Sprintf("Unread messages: %d,", c.unread)
			if len(summary) != 1 || !strings.Contains(summary[0], want) {
				t.Fatalf("summary %q, want %q", summary, want)
			}
		})
	}
}

func TestTheResumeGivesTheLeadOneSummary(t *testing.T) {
	v := pausedLead(t)
	for i := 1; i <= 70; i++ {
		v.dropFile(t, fmt.Sprintf("%02d", i), strings.Replace(dropTask, "alert-4711", fmt.Sprintf("alert-%d", i), 1))
	}
	v.tick(t)
	for _, tk := range []task.Task{
		{ID: "t71", State: task.Escalated, Source: "lead"},
		{ID: "t72", State: task.Working, Source: "lead", Dir: "/work/t72", Blocked: task.Block{Agent: "worker-t72", Text: "Which branch?", Since: v.clock.now, Worker: true}},
	} {
		tk.Title, tk.Description, tk.Goal = "Title", "Do it.", "Done."
		if err := v.st.Create(tk); err != nil {
			t.Fatal(err)
		}
	}

	// A second pause before the first tick after the resume adds nothing.
	v.setPause(t, false)
	v.setPause(t, true)
	v.tick(t)
	v.setPause(t, false)
	v.waitAndTick(t)
	v.waitAndTick(t)

	got := v.given("lead")
	ids := "1, t2, t3, t4, t5, t6, t7, t8, t9, t10, t11, t12, t13, t14, t15, t16, t17, t18, t19, t20"
	// The 70 new-task messages are unread.
	want := "The pause of the factory has ended. New tasks: 70: t" + ids + " and 50 more. " +
		"Unread messages: 70, and sfy inbox shows them. Tasks that wait for you: 2: t71 (escalated), t72 (working, blocked)."
	summaries := slices.DeleteFunc(slices.Clone(got), func(s string) bool { return !strings.Contains(s, want) })
	alerted := slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "New task t") })
	if len(summaries) == 0 || alerted {
		t.Fatalf("the lead got %q, want only %q", got, want)
	}
	stored := len(v.bodies(t, "lead", "The pause of the factory has ended"))
	if stored != 1 {
		t.Fatalf("%d summaries, want 1", stored)
	}
	unread := len(v.bodies(t, "lead", "New task t"))
	if unread != 70 {
		t.Fatalf("%d new-task messages are unread, want 70", unread)
	}
}
