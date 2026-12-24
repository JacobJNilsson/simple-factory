package engine_test

// The tests in this file check that sfy reminds the lead of an open blocked report until the report is answered.
// Each test counts its minutes from the first report.

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/store"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// blockNotes returns the lead's messages that remind it of a blocked report.
func (v env) blockNotes(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, m := range v.inbox(t, "lead") {
		if strings.Contains(m.Body, "for an answer to") {
			out = append(out, m.Body)
		}
	}
	return out
}

// tickAt sets the clock to the given number of minutes after asked, then ticks.
func (v env) tickAt(t *testing.T, asked time.Time, minute int) {
	t.Helper()
	v.clock.now = asked.Add(time.Duration(minute) * time.Minute)
	v.tick(t)
}

// restart replaces the engine with a new one on the given store and the same clock.
func (v *env) restart(st store.Store) {
	cfg := config.Config{ReviewRounds: 3, MaxWorkers: 2, ResendMinutes: 5}
	v.e = engine.New(st, v.l, v.ch, v.ws, cfg, v.clock)
	engine.ApplyHooksInline(v.e)
}

// twoBlocked starts the workers of t1 and t2 and lets both report blocked.
func (v env) twoBlocked(t *testing.T) {
	t.Helper()
	v.queue(t, 2)
	v.tick(t)
	mustOK(t, v.run("worker-t1", "t1", "report blocked", "Which branch?"))
	mustOK(t, v.run("worker-t2", "t2", "report blocked", "Which tag?"))
}

// bothNotes is the one reminder for the two blocks of twoBlocked after 15 minutes.
const bothNotes = "Task t1 has waited 15 minutes for an answer to worker-t1. " +
	"Answer with sfy send worker-t1 <text>, sfy task feedback t1 <text> or sfy escalate t1 <text>. The question: Which branch?\n" +
	"Task t2 has waited 15 minutes for an answer to worker-t2. " +
	"Answer with sfy send worker-t2 <text>, sfy task feedback t2 <text> or sfy escalate t2 <text>. The question: Which tag?"

func TestABlockedReportRemindsTheLead(t *testing.T) {
	v := newEnv(t)
	blockedBy((*env).working, "worker-t1")(&v, t)
	asked := v.clock.now

	for _, step := range []struct{ minute, want int }{{14, 0}, {15, 1}, {44, 1}, {45, 2}, {75, 3}} {
		v.tickAt(t, asked, step.minute)

		got := v.blockNotes(t)
		if len(got) != step.want {
			t.Errorf("at %d minutes got %d notes, want %d: %q", step.minute, len(got), step.want, got)
		}
	}
}

// No tick runs between the answer and the new report, so sfy never sees the task without a block.
func TestABlockAfterAnAnswerStartsItsOwnReminders(t *testing.T) {
	v := newEnv(t)
	blockedBy((*env).working, "worker-t1")(&v, t)
	asked := v.clock.now
	v.tickAt(t, asked, 15)
	v.clock.now = asked.Add(20 * time.Minute)
	mustOK(t, v.run("lead", "", "send", "Use main.", "worker-t1"))
	mustOK(t, v.run("worker-t1", "t1", "report blocked", "Which tag?"))

	v.tickAt(t, asked, 35)

	got := v.blockNotes(t)
	if len(got) != 2 {
		t.Errorf("got %d notes, want 2: %q", len(got), got)
	}
}

func TestALateFirstTickSendsOneReminderForAllMissedTimes(t *testing.T) {
	v := newEnv(t)
	blockedBy((*env).working, "worker-t1")(&v, t)
	asked := v.clock.now

	v.tickAt(t, asked, 50)
	v.tickAt(t, asked, 55)

	got := v.blockNotes(t)
	if len(got) != 1 {
		t.Errorf("got %d notes, want 1: %q", len(got), got)
	}
}

func TestTheNoteNamesTheTaskTheAgentAndTheQuestion(t *testing.T) {
	long := strings.Repeat("å", 300)
	tests := []struct {
		name     string
		setup    func(*env, *testing.T)
		agent    string
		question string
		want     string
	}{
		{"a worker", (*env).working, "worker-t1", "Which branch?",
			"Task t1 has waited 15 minutes for an answer to worker-t1. " +
				"Answer with sfy send worker-t1 <text>, sfy task feedback t1 <text> or sfy escalate t1 <text>. The question: Which branch?"},
		{"a reviewer", (*env).firstReview, "review-t1-1", "Which branch?",
			"Task t1 has waited 15 minutes for an answer to review-t1-1. " +
				"Answer with sfy send review-t1-1 <text> or sfy escalate t1 <text>. The question: Which branch?"},
		{"a long question", (*env).working, "worker-t1", long,
			"Task t1 has waited 15 minutes for an answer to worker-t1. " +
				"Answer with sfy send worker-t1 <text>, sfy task feedback t1 <text> or sfy escalate t1 <text>. The question: " +
				strings.Repeat("å", 200) + "..."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newEnv(t)
			tt.setup(&v, t)
			mustOK(t, v.run(tt.agent, "t1", "report blocked", tt.question))

			v.tickAt(t, v.clock.now, 15)

			got := v.blockNotes(t)
			if !slices.Equal(got, []string{tt.want}) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestOneReminderNamesEveryDueTask(t *testing.T) {
	v := newEnv(t)
	v.twoBlocked(t)

	v.tickAt(t, v.clock.now, 15)

	got := v.blockNotes(t)
	if !slices.Equal(got, []string{bothNotes}) {
		t.Errorf("got %q, want %q", got, bothNotes)
	}
}

// refusingStore fails each Send with err while err is set.
type refusingStore struct {
	store.Store
	err error
}

func (s *refusingStore) Send(m store.Message) error {
	if s.err != nil {
		return s.err
	}
	return s.Store.Send(m)
}

func TestAFailedReminderGoesOutAtTheNextTick(t *testing.T) {
	v := newEnv(t)
	v.twoBlocked(t)
	asked := v.clock.now
	st := &refusingStore{Store: v.st, err: errors.New("disk full")}
	v.restart(st)
	v.clock.now = asked.Add(15 * time.Minute)
	err := v.e.Tick()
	if !errors.Is(err, st.err) {
		t.Fatalf("Tick: got %v, want %v", err, st.err)
	}
	st.err = nil

	v.tickAt(t, asked, 15)

	got := v.blockNotes(t)
	if !slices.Equal(got, []string{bothNotes}) {
		t.Errorf("got %q, want %q", got, bothNotes)
	}
}

func TestAnAnswerStopsTheReminders(t *testing.T) {
	tests := []struct {
		name   string
		setup  func(*env, *testing.T)
		agent  string
		answer func(env) protocol.Answer
		want   int
	}{
		{"a message from the lead", (*env).working, "worker-t1",
			func(v env) protocol.Answer { return v.run("lead", "", "send", "Use main.", "worker-t1") }, 1},
		{"feedback", (*env).working, "worker-t1",
			func(v env) protocol.Answer { return v.run("lead", "", "task feedback", "Use main.", "t1") }, 1},
		{"a progress report", (*env).working, "worker-t1",
			func(v env) protocol.Answer { return v.run("worker-t1", "t1", "report progress", "Going on.") }, 1},
		{"a done report", (*env).working, "worker-t1",
			func(v env) protocol.Answer { return v.run("worker-t1", "t1", "report done", "All done.") }, 1},
		{"a cancel", (*env).working, "worker-t1",
			func(v env) protocol.Answer { return v.run("lead", "", "task cancel", "", "t1") }, 1},
		{"a message to another agent is no answer", (*env).firstReview, "review-t1-1",
			func(v env) protocol.Answer { return v.run("lead", "", "send", "Wait.", "worker-t1") }, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newEnv(t)
			blockedBy(tt.setup, tt.agent)(&v, t)
			asked := v.clock.now
			v.tickAt(t, asked, 15)
			v.clock.now = asked.Add(20 * time.Minute)

			mustOK(t, tt.answer(v))
			v.tickAt(t, asked, 45)
			v.tickAt(t, asked, 75)

			got := v.blockNotes(t)
			if len(got) != tt.want {
				t.Errorf("got %d notes, want %d: %q", len(got), tt.want, got)
			}
		})
	}
}

func TestAnEscalatedTaskGetsNoReminder(t *testing.T) {
	v := newEnv(t)
	blockedBy((*env).working, "worker-t1")(&v, t)
	asked := v.clock.now
	v.clock.now = asked.Add(5 * time.Minute)
	mustOK(t, v.run("lead", "", "escalate", "", "t1", "need", "a", "decision"))

	v.tickAt(t, asked, 15)
	v.tickAt(t, asked, 60)

	got := v.blockNotes(t)
	if len(got) != 0 {
		t.Errorf("got %q, want no note", got)
	}
}

func TestARestartKeepsTheReminders(t *testing.T) {
	v := newEnv(t)
	blockedBy((*env).working, "worker-t1")(&v, t)
	asked := v.clock.now
	v.tickAt(t, asked, 20)

	v.restart(v.st)

	want := task.Block{Agent: "worker-t1", Text: "Which branch?", Since: asked, Worker: true}
	blocked := v.state(t, "t1").Blocked
	if blocked != want {
		t.Fatalf("got block %+v, want %+v", blocked, want)
	}
	// The new engine does not know of the note at 20 minutes, so it sends one for the due time at 15.
	for _, step := range []struct{ minute, want int }{{25, 2}, {30, 2}, {45, 3}} {
		v.tickAt(t, asked, step.minute)

		got := v.blockNotes(t)
		if len(got) != step.want {
			t.Errorf("at %d minutes got %d notes, want %d: %q", step.minute, len(got), step.want, got)
		}
	}
}

// A block of an agent that no longer runs counts as none, however old it is.
func TestAStaleBlockGetsNoReminder(t *testing.T) {
	v := newEnv(t)
	v.earlierReviewerBlock(t)
	start := v.clock.now
	tk := v.state(t, "t1")
	tk.Blocked.Since = start.Add(-time.Hour)
	err := v.st.Save(tk)
	if err != nil {
		t.Fatalf("Save: %s", err)
	}

	v.tickAt(t, start, 0)
	v.tickAt(t, start, 30)

	got := v.blockNotes(t)
	if len(got) != 0 {
		t.Errorf("got %q, want no note", got)
	}
}
