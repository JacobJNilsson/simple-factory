package delivery_test

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/arrival"
	"github.com/JacobJNilsson/simple-factory/internal/engine/delivery"
	"github.com/JacobJNilsson/simple-factory/internal/store"
)

const (
	worker       = "worker-t1"
	newNote      = "New message. Run: sfy inbox"
	stuckNote    = "You have undelivered notes. Run: sfy inbox"
	reminderText = "Your turn ended without a report."
)

// marked returns the text of the nth plain note of a rig, which ends with its mark.
func marked(text string, nth int) string {
	return fmt.Sprintf("%s\n[sfy-id note-%d]", text, nth)
}

// fakePanes records the text that sfy types.
type fakePanes struct {
	sent    []string
	dead    map[string]bool
	sendErr error
	// failOn limits sendErr to the send of this text. Empty means every send.
	failOn   string
	aliveErr error
}

func (f *fakePanes) Send(name, text string) error {
	if f.sendErr != nil && (f.failOn == "" || f.failOn == text) {
		return f.sendErr
	}
	f.sent = append(f.sent, name+": "+text)
	return nil
}

func (f *fakePanes) Ready(string) bool { return false }

func (f *fakePanes) Alive(name string) (bool, error) {
	if f.aliveErr != nil {
		return false, f.aliveErr
	}
	return !f.dead[name], nil
}

// fakeChannel takes text without typing. It keeps the ids of the messages that it took, until take empties them.
type fakeChannel struct {
	canDeliver bool
	deliverErr error
	delivered  []string
	pending    map[string][]string
	stuck      bool
	drained    string
	drainErr   error
	canTell    bool
	// signs holds the sign of each message id. An id without one gets CannotTell.
	signs map[string]arrival.Sign
}

func (f *fakeChannel) Deliver(name, text, messageID string) (bool, error) {
	if f.deliverErr != nil {
		return false, f.deliverErr
	}
	if !f.canDeliver {
		return false, nil
	}
	// The note file never holds a message twice.
	if messageID != "" && slices.Contains(f.pending[name], messageID) {
		return true, nil
	}
	f.delivered = append(f.delivered, name+": "+text)
	if messageID != "" {
		f.pending[name] = append(f.pending[name], messageID)
	}
	return true, nil
}

func (f *fakeChannel) DeliverNote(name, text, id string) (bool, error) {
	return f.Deliver(name, text, id)
}

func (f *fakeChannel) Stuck(string) bool { return f.stuck }

func (f *fakeChannel) Pending(name string) bool { return len(f.pending[name]) > 0 }

func (f *fakeChannel) CanTell(string) (bool, string) { return f.canTell, "" }

func (f *fakeChannel) Signs(_ string, ids []string) []arrival.Sign {
	signs := make([]arrival.Sign, len(ids))
	for i, id := range ids {
		// A provider that cannot tell gives each text the zero sign, which is CannotTell.
		if f.canTell {
			signs[i] = f.signs[id]
		}
	}
	return signs
}

func (f *fakeChannel) Drain(string) (string, error) {
	if f.drainErr != nil {
		return "", f.drainErr
	}
	d := f.drained
	f.drained = ""
	return d, nil
}

// take empties the delivered text of a session, as the note hook of the provider does, and returns the message ids.
func (f *fakeChannel) take(name string) []string {
	ids := f.pending[name]
	f.pending[name] = nil
	return ids
}

// rig holds a Delivery with its fakes and a clock that the test sets.
type rig struct {
	t      *testing.T
	st     store.Store
	panes  *fakePanes
	ch     *fakeChannel
	d      hooked
	dir    string
	deps   delivery.Deps
	now    time.Time
	log    bytes.Buffer
	seq    int
	notes  int
	norun  map[string]bool
	regist bool
	// held lists the sessions for which Holds answers true.
	held map[string]bool
}

// newRig builds a Delivery with a resend of five minutes and a grace of four seconds.
func newRig(t *testing.T) *rig {
	t.Helper()
	return newRigWith(t, 4*time.Second, true)
}

func newRigWith(t *testing.T, grace time.Duration, withChannel bool) *rig {
	t.Helper()
	dir := t.TempDir()
	st := store.Files(dir)
	r := &rig{t: t, st: st, dir: dir, panes: &fakePanes{}, now: time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC), norun: map[string]bool{}, held: map[string]bool{}}
	r.ch = &fakeChannel{pending: map[string][]string{}, signs: map[string]arrival.Sign{}}
	r.deps = delivery.Deps{
		Panes: r.panes, Mailbox: st, Now: func() time.Time { return r.now },
		NewID: func() string {
			r.notes++
			return fmt.Sprintf("note-%d", r.notes)
		},
		Logf:       func(format string, args ...any) { fmt.Fprintf(&r.log, format+"\n", args...) },
		Registered: func() bool { return r.regist },
		Runs:       func(name string) bool { return !r.norun[name] },
		Holds:      func(name string) bool { return r.held[name] },
		Resend:     5 * time.Minute, Grace: grace,
	}
	if withChannel {
		r.deps.Channel = r.ch
	}
	r.restart()
	return r
}

// restart builds a new Delivery on the same store and fakes, as a restart of sfy does.
func (r *rig) restart() { r.d = hooked{delivery.New(r.deps), r.st} }

func (r *rig) advance(d time.Duration) { r.now = r.now.Add(d) }

// store keeps a message for a receiver without telling the Delivery.
func (r *rig) store(to, body string) {
	r.t.Helper()
	r.seq++
	m := store.Message{ID: fmt.Sprintf("%06d", r.seq), From: "lead", To: to, Body: body, Created: r.now}
	if err := r.st.Send(m); err != nil {
		r.t.Fatal(err)
	}
}

// message stores a message and tells the Delivery, as the engine does.
func (r *rig) message(to, body string) {
	r.t.Helper()
	r.store(to, body)
	if err := r.d.Message(to, "new message"); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) turnEnded(name string) {
	r.t.Helper()
	if err := r.d.TurnEnded(name, ""); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) idle(name string) {
	r.t.Helper()
	if err := r.d.Idle(name); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) tick(names ...string) {
	r.t.Helper()
	if err := r.d.Tick(names); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) unread(name string) []store.Message {
	r.t.Helper()
	msgs, err := r.st.Unread(name)
	if err != nil {
		r.t.Fatal(err)
	}
	return msgs
}

// unmarked returns the sent lines without their mark lines, for a test that is not about marks.
func unmarked(sent []string) []string {
	out := slices.Clone(sent)
	for i := range out {
		out[i], _, _ = strings.Cut(out[i], "\n[sfy-id ")
	}
	return out
}

func (r *rig) wantTyped(want ...string) {
	r.t.Helper()
	if !slices.Equal(r.panes.sent, want) {
		r.t.Fatalf("typed %q, want %q", r.panes.sent, want)
	}
}

// wantTypedUnmarked checks what sfy typed, apart from the mark lines.
func (r *rig) wantTypedUnmarked(want ...string) {
	r.t.Helper()
	got := unmarked(r.panes.sent)
	if !slices.Equal(got, want) {
		r.t.Fatalf("typed %q, want %q", r.panes.sent, want)
	}
}

func (r *rig) wantNothingTyped() {
	r.t.Helper()
	if len(r.panes.sent) != 0 {
		r.t.Fatalf("typed %q", r.panes.sent)
	}
}

func TestAMessageForASessionThatWaitsGoesThroughTheChannelWithItsSenderAndText(t *testing.T) {
	r := newRig(t)
	r.ch.canDeliver = true
	r.turnEnded(worker)

	r.message(worker, "Please rebase.")

	if want := []string{worker + ": From lead:\nPlease rebase.\n[sfy-id 000001]"}; !slices.Equal(r.ch.delivered, want) {
		t.Fatalf("delivered %q, want %q", r.ch.delivered, want)
	}
	r.wantNothingTyped()
}

func TestADeliveredMessageStaysUnreadUntilTheSessionTakesIt(t *testing.T) {
	r := newRig(t)
	r.ch.canDeliver = true
	r.turnEnded(worker)

	r.message(worker, "Please rebase.")

	if got := r.unread(worker); len(got) != 1 {
		t.Fatalf("unread after delivery: %+v", got)
	}
	out, err := r.d.Inbox(worker)
	if err != nil || out != "From lead:\nPlease rebase.\n[sfy-id 000001]\n\n" {
		t.Fatalf("inbox shows %q, %v", out, err)
	}
}

func TestQueuedMessagesAreLoggedAsQueuedAndNotAsDelivered(t *testing.T) {
	r := newRig(t)
	r.ch.canDeliver = true
	r.turnEnded(worker)

	r.message(worker, "Please rebase.")

	if got := r.log.String(); !strings.Contains(got, "messages queued in the note file of worker-t1") || strings.Contains(got, "delivered to") {
		t.Fatalf("log %q", got)
	}
}

func TestASessionWhoseHookLeavesTheMessageUnreadGetsTheNoteTyped(t *testing.T) {
	r := newRig(t)
	r.ch.canDeliver = true
	r.turnEnded(worker)
	r.message(worker, "Please rebase.")
	r.advance(5 * time.Second)

	r.tick(worker)

	r.wantTyped(worker + ": " + newNote)
	if !strings.Contains(r.log.String(), "note typed to worker-t1: the hook left its messages unread") {
		t.Fatalf("log %q", r.log.String())
	}
}

func TestNoNoteIsTypedWhileTheHookStillHasTime(t *testing.T) {
	r := newRig(t)
	r.ch.canDeliver = true
	r.turnEnded(worker)
	r.message(worker, "Please rebase.")
	r.advance(time.Second)

	r.tick(worker)

	r.wantNothingTyped()
}

func TestTextThatTheHookTookFromAnIdleSessionIsTypedOnceWhenNoTurnStarts(t *testing.T) {
	r := newRig(t)
	r.ch.canDeliver = true
	r.turnEnded(worker)
	r.message(worker, "Please rebase.")
	r.d.Took(worker, "From lead:\nPlease rebase.", r.ch.take(worker)...)

	r.advance(59 * time.Second)
	r.tick(worker)
	r.wantNothingTyped()

	r.advance(time.Second)
	r.tick(worker)
	r.advance(time.Hour)
	r.tick(worker)

	r.wantTyped(worker + ": From lead:\nPlease rebase.")
	want := "messages typed to worker-t1: the hook took them and no turn started"
	got := r.log.String()
	if !strings.Contains(got, want) {
		t.Fatalf("log %q", got)
	}
}

// A control character could end the bracketed paste, and the rest of the text would then act as key presses.
func TestEachTextThatTheHookTookIsTypedAloneWithoutControlCharacters(t *testing.T) {
	r := newRig(t)
	r.turnEnded(worker)
	r.d.Took(worker, "a\x1b[201~b\r\nc\td")
	r.d.Took(worker, "two")

	r.advance(time.Minute)
	r.tick(worker)

	r.wantTyped(worker+": a[201~b\nc\td", worker+": two")
}

func TestATakenTextOverTheSendLimitGoesBackToUnread(t *testing.T) {
	cases := []struct {
		name   string
		bytes  int
		typed  string
		unread int
	}{
		{name: "at the limit", bytes: 12 * 1024, typed: strings.Repeat("a", 12*1024), unread: 0},
		{name: "over the limit", bytes: 12*1024 + 1, typed: "You have new messages. Run: sfy inbox", unread: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t)
			r.turnEnded(worker)
			r.store(worker, "big")
			err := r.st.MarkRead(worker, []string{"000001"})
			if err != nil {
				t.Fatalf("MarkRead: %s", err)
			}
			r.d.Took(worker, strings.Repeat("a", c.bytes), "000001")

			r.advance(time.Minute)
			r.tick(worker)

			r.wantTyped(worker + ": " + c.typed)
			if got := r.unread(worker); len(got) != c.unread {
				t.Fatalf("unread %+v", got)
			}
		})
	}
}

func TestARestartTextOverTheSendLimitIsCutBetweenCharacters(t *testing.T) {
	r := newRig(t)
	const end = "\nThe text is cut here. Report blocked and ask the lead for the rest."

	err := r.d.Restarted(worker, strings.Repeat("é", 12*1024))

	if err != nil {
		t.Fatalf("Restarted: %s", err)
	}
	r.wantTyped(worker + ": " + strings.Repeat("é", (12*1024-len(end))/2) + end)
}

// The first text starts a turn, so its busy report arrives while the second text still waits for a send.
func TestATextThatAPaneSendFailedOnIsTypedDespiteALaterReport(t *testing.T) {
	r := newRig(t)
	r.turnEnded(worker)
	r.d.Took(worker, "one")
	r.d.Took(worker, "two")
	r.panes.sendErr, r.panes.failOn = errors.New("command too long"), "two"
	r.advance(time.Minute)
	err := r.d.Tick([]string{worker})
	if err == nil {
		t.Fatal("Tick hides the failed send")
	}
	r.panes.sendErr = nil
	r.d.Busy(worker)

	r.tick(worker)

	r.wantTyped(worker+": one", worker+": two")
}

// sfy lead interrupt stops no turn of a session that the hook left idle.
func TestAnInterruptKeepsTheTextThatTheHookTook(t *testing.T) {
	r := newRig(t)
	r.turnEnded(worker)
	r.d.Took(worker, "Please rebase.")
	r.d.Interrupted(worker)

	r.advance(time.Minute)
	r.tick(worker)

	r.wantTyped(worker + ": Please rebase.")
}

func TestTextThatTheHookTookIsNotTyped(t *testing.T) {
	take := func(r *rig) { r.d.Took(worker, "Please rebase.") }
	cases := []struct {
		name string
		// before and after run around the take of a session whose turn ended.
		before, after func(r *rig)
	}{
		{name: "from a busy session", before: func(r *rig) { r.d.Busy(worker) }},
		{name: "into an open dialog", before: func(r *rig) { r.d.Prompted(worker) }},
		{name: "before a busy report", after: func(r *rig) { r.d.Busy(worker) }},
		{name: "before a finished tool call", after: func(r *rig) { r.d.ToolDone(worker) }},
		{name: "before a prompt", after: func(r *rig) { r.d.Prompted(worker) }},
		{name: "before a turn end", after: func(r *rig) { r.turnEnded(worker) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t)
			r.turnEnded(worker)
			if c.before != nil {
				c.before(r)
			}
			take(r)
			r.advance(59 * time.Second)
			if c.after != nil {
				c.after(r)
			}

			r.advance(time.Hour)
			r.tick(worker)

			r.wantNothingTyped()
		})
	}
}

// A report a minute after the take says nothing about the text, and no tick ran in between here.
func TestATextThatWaitedAMinuteForASignIsTypedDespiteALaterReport(t *testing.T) {
	cases := []struct {
		name   string
		report func(r *rig)
	}{
		{name: "busy", report: func(r *rig) { r.d.Busy(worker) }},
		{name: "finished tool call", report: func(r *rig) { r.d.ToolDone(worker) }},
		{name: "prompt that a tool call closed", report: func(r *rig) {
			r.d.Prompted(worker)
			r.d.ToolDone(worker)
		}},
		{name: "turn end", report: func(r *rig) { r.turnEnded(worker) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t)
			r.turnEnded(worker)
			r.d.Took(worker, "Please rebase.")
			r.advance(time.Minute)
			c.report(r)

			r.tick(worker)

			r.wantTyped(worker + ": Please rebase.")
		})
	}
}

// The turn that the second text starts must not hide that the first text started none.
func TestALaterTakeKeepsItsOwnWaitForASign(t *testing.T) {
	r := newRig(t)
	r.turnEnded(worker)
	r.d.Took(worker, "one")
	r.advance(3 * time.Minute)
	r.d.Took(worker, "two")
	r.d.Busy(worker)
	r.turnEnded(worker)

	r.tick(worker)

	r.wantTyped(worker + ": one")
}

// An idle report says that the session waits for input, so the text started no turn.
func TestATakenTextIsTypedAtTheNextTickAfterAnIdleReport(t *testing.T) {
	r := newRig(t)
	r.turnEnded(worker)
	r.d.Took(worker, "Please rebase.")
	r.idle(worker)

	r.tick(worker)

	r.wantTyped(worker + ": Please rebase.")
}

// sfy inbox empties the unread list, and no hook reports a turn for it here.
func TestASessionWhoseUnreadListEmptiedWithNoHookReportStillWaits(t *testing.T) {
	r := newRig(t)
	r.ch.canDeliver = true
	r.turnEnded(worker)
	r.message(worker, "Please rebase.")
	_, err := r.d.Inbox(worker)
	if err != nil {
		t.Fatalf("Inbox: %s", err)
	}
	r.tick(worker)

	outcome, err := r.d.Command(worker, "/compact")

	if err != nil || outcome != delivery.Given {
		t.Fatalf("outcome %v, err %v", outcome, err)
	}
	r.wantTyped(worker + ": /compact")
}

func TestTheLogSaysWhatEmptiedTheUnreadList(t *testing.T) {
	tests := []struct {
		name string
		read func(r *rig)
		want string
	}{
		{"the hook", func(r *rig) { r.hookTakes(worker) }, "messages taken by the hook of worker-t1"},
		{"sfy inbox", func(r *rig) {
			if _, err := r.d.Inbox(worker); err != nil {
				t.Fatal(err)
			}
		}, "messages read by sfy inbox of worker-t1"},
		{"another reader", func(r *rig) {
			if err := r.st.MarkRead(worker, []string{"000001"}); err != nil {
				t.Fatal(err)
			}
		}, "unread list of worker-t1 emptied"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t)
			r.ch.canDeliver = true
			r.d.Busy(worker)
			r.message(worker, "Please rebase.")
			tt.read(r)

			r.tick(worker)

			lines := strings.Split(strings.TrimSpace(r.log.String()), "\n")
			if got := lines[len(lines)-1]; got != tt.want {
				t.Fatalf("last log line %q, want %q", got, tt.want)
			}
		})
	}
}

// A hook empties the note file before it reports the take, so sfy hears nothing from a hook that is killed between the two.
func TestAMessageThatStaysUnreadOutsideTheNoteFileIsQueuedAgainAfter30Seconds(t *testing.T) {
	// hookDies empties the note file and reports nothing.
	hookDies := func(r *rig) { r.ch.take(worker) }
	tests := []struct {
		name string
		then func(r *rig)
		want int
	}{
		{"the hook died", hookDies, 2},
		{"the hook died after sfy typed the note", func(r *rig) {
			r.turnEnded(worker)
			r.advance(5 * time.Second)
			r.tick(worker)
			hookDies(r)
		}, 2},
		{"the hook took it", func(r *rig) { r.hookTakes(worker) }, 1},
		{"sfy holds the notes", func(r *rig) { hookDies(r); r.held[worker] = true }, 1},
		{"the session is gone", func(r *rig) { hookDies(r); r.panes.dead = map[string]bool{worker: true} }, 1},
		{"the file still holds it", func(*rig) {}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t)
			r.ch.canDeliver = true
			r.d.Busy(worker)
			r.message(worker, "Please rebase.")
			tt.then(r)

			r.tick(worker)
			r.advance(30*time.Second - time.Nanosecond)
			r.tick(worker)
			if len(r.ch.delivered) != 1 {
				t.Fatalf("delivered before 30 seconds: %q", r.ch.delivered)
			}
			r.advance(time.Nanosecond)
			r.tick(worker)

			if len(r.ch.delivered) != tt.want {
				t.Fatalf("delivered %q, want %d", r.ch.delivered, tt.want)
			}
		})
	}
}

func TestSfyTypesTheNoteAfterTheGraceWhenTheHookDiesAtEveryRequeue(t *testing.T) {
	// The grace spans several requeues, so a requeue that restarted it would put off the note for ever.
	r := newRigWith(t, 5*time.Minute, true)
	r.ch.canDeliver = true
	r.turnEnded(worker)
	r.message(worker, "Please rebase.")
	r.ch.pending[worker] = nil
	r.tick(worker)
	for range 9 {
		r.advance(30 * time.Second)
		r.tick(worker)
		r.ch.pending[worker] = nil
	}
	r.wantNothingTyped()

	r.advance(30 * time.Second)
	r.tick(worker)

	r.wantTyped(worker + ": " + newNote)
}

func TestAQueuedMessageThatTheTurnEndDrainTookIsNeverTyped(t *testing.T) {
	r := newRig(t)
	r.ch.canDeliver = true
	r.turnEnded(worker)
	r.d.Busy(worker)
	r.message(worker, "Please rebase.")
	// The Stop hook drains the note and reports the take.
	r.hookTakes(worker)

	r.advance(10 * time.Minute)
	r.tick(worker)

	if len(r.panes.sent) != 0 || !strings.Contains(r.log.String(), "messages taken by the hook of worker-t1") {
		t.Fatalf("typed %q, log %q", r.panes.sent, r.log.String())
	}
}

func TestInboxShowsTheTextThatNoHookDrained(t *testing.T) {
	r := newRig(t)
	r.ch.drained = "Task t1 is approved."

	out, err := r.d.Inbox(worker)

	if err != nil || out != "Task t1 is approved.\n" {
		t.Fatalf("inbox shows %q, %v", out, err)
	}
}

func TestInboxShowsTheMessagesWhenTheDrainFails(t *testing.T) {
	r := newRig(t)
	r.store(worker, "Please rebase.")
	r.ch.drainErr = errors.New("no folder")

	out, err := r.d.Inbox(worker)

	if err != nil || out != "From lead:\nPlease rebase.\n[sfy-id 000001]\n\n" {
		t.Fatalf("inbox shows %q, %v", out, err)
	}
	if got := r.unread(worker); len(got) != 0 {
		t.Fatalf("unread %+v", got)
	}
}

func TestInboxReturnsMessagesOldestFirstAndThenNothing(t *testing.T) {
	r := newRig(t)
	r.store(worker, "first")
	r.store(worker, "second")

	a, errA := r.d.Inbox(worker)
	b, errB := r.d.Inbox(worker)

	if errA != nil || errB != nil {
		t.Fatalf("errors %v, %v", errA, errB)
	}
	if i, j := strings.Index(a, "first"), strings.Index(a, "second"); i < 0 || j < i {
		t.Fatalf("order: %q", a)
	}
	if b != "" {
		t.Fatalf("second inbox: %q", b)
	}
}

func TestInboxWithoutAChannelShowsTheMessages(t *testing.T) {
	r := newRigWith(t, time.Second, false)
	r.store(worker, "Please rebase.")

	out, err := r.d.Inbox(worker)

	if err != nil || out != "From lead:\nPlease rebase.\n[sfy-id 000001]\n\n" {
		t.Fatalf("inbox shows %q, %v", out, err)
	}
}

func TestATypedNoteForASessionWithStuckTextPointsToInbox(t *testing.T) {
	r := newRig(t)
	r.ch.stuck = true

	if err := r.d.TurnEnded(worker, reminderText); err != nil {
		t.Fatal(err)
	}

	r.wantTyped(marked(worker+": "+reminderText, 1), worker+": "+stuckNote)
}

// Each row fails the send of a text once. The text stays, and the session gets it once after the pane works again.
func TestAFailedSendKeepsTheText(t *testing.T) {
	note := func(r *rig, text string) {
		_, err := r.d.Note(worker, text)
		if err != nil {
			r.t.Fatalf("Note: %s", err)
		}
	}
	command := func(r *rig, text string) {
		_, err := r.d.Command(worker, text)
		if err != nil {
			r.t.Fatalf("Command: %s", err)
		}
	}
	tests := []struct {
		name     string
		hold     func(r *rig)
		reminder string
		retry    func(r *rig)
		typed    []string
	}{
		{
			name: "held note",
			hold: func(r *rig) { note(r, "one"); note(r, "two") },
			retry: func(r *rig) {
				// The session still waits, but a command does not overtake a held note.
				command(r, "/compact")
				r.advance(5 * time.Minute)
				r.tick(worker)
			},
			typed: []string{marked(worker+": one", 1), marked(worker+": two", 2)},
		},
		{
			name: "held command",
			hold: func(r *rig) { command(r, "/compact") },
			// A newer command does not overtake the one that failed.
			retry: func(r *rig) {
				command(r, "/model opus")
				r.turnEnded(worker)
				r.turnEnded(worker)
			},
			typed: []string{worker + ": /compact", worker + ": /model opus"},
		},
		{
			name:     "reminder",
			hold:     func(*rig) {},
			reminder: reminderText,
			retry: func(r *rig) {
				r.advance(5 * time.Minute)
				r.tick(worker)
			},
			typed: []string{marked(worker+": "+reminderText, 1)},
		},
		{
			name:     "reminder that the next turn end brings again",
			hold:     func(*rig) {},
			reminder: reminderText,
			retry: func(r *rig) {
				err := r.d.TurnEnded(worker, reminderText)
				if err != nil {
					r.t.Fatalf("TurnEnded: %s", err)
				}
			},
			typed: []string{marked(worker+": "+reminderText, 1)},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.d.Working(worker)
			tc.hold(r)
			r.panes.sendErr = errors.New("no pane")
			err := r.d.TurnEnded(worker, tc.reminder)
			if err == nil {
				t.Fatal("TurnEnded hides the failed send")
			}
			r.panes.sendErr = nil

			tc.retry(r)

			r.wantTyped(tc.typed...)
		})
	}
}

func TestACommandThatAlwaysFailsToSendStopsNoHeldNote(t *testing.T) {
	r := newRig(t)
	r.d.Working(worker)
	_, err := r.d.Command(worker, "/compact")
	if err != nil {
		t.Fatalf("Command: %s", err)
	}
	_, err = r.d.Note(worker, "sfy restarted.")
	if err != nil {
		t.Fatalf("Note: %s", err)
	}
	r.panes.sendErr, r.panes.failOn = errors.New("command too long"), "/compact"
	err = r.d.TurnEnded(worker, "")
	if err == nil {
		t.Fatal("TurnEnded hides the failed send")
	}
	r.advance(5 * time.Minute)

	r.tick(worker)

	r.wantTyped(marked(worker+": sfy restarted.", 1))
}

func TestTheReminderGoesThroughTheChannelWhenItCan(t *testing.T) {
	r := newRig(t)
	r.ch.canDeliver = true

	if err := r.d.TurnEnded(worker, reminderText); err != nil {
		t.Fatal(err)
	}

	if want := []string{marked(worker+": "+reminderText, 1)}; !slices.Equal(r.ch.delivered, want) {
		t.Fatalf("delivered %q, want %q", r.ch.delivered, want)
	}
	r.wantNothingTyped()
}

func TestSeveralUnreadMessagesAreDeliveredOneByOne(t *testing.T) {
	r := newRig(t)
	r.message(worker, "one")
	r.message(worker, "two")
	r.ch.canDeliver = true

	r.turnEnded(worker)

	if want := []string{worker + ": From lead:\none\n[sfy-id 000001]", worker + ": From lead:\ntwo\n[sfy-id 000002]"}; !slices.Equal(r.ch.delivered, want) {
		t.Fatalf("delivered %q, want %q", r.ch.delivered, want)
	}
}

func TestAMessageTheChannelCannotDeliverIsTypedAndStaysUnread(t *testing.T) {
	r := newRig(t)
	r.turnEnded(worker)

	r.message(worker, "Please rebase.")

	r.wantTyped(worker + ": " + newNote)
	if got := r.unread(worker); len(got) != 1 {
		t.Fatalf("unread %+v", got)
	}
}

func TestAMessageWithNoChannelIsTyped(t *testing.T) {
	r := newRigWith(t, time.Second, false)
	r.turnEnded(worker)

	r.message(worker, "Please rebase.")

	r.wantTyped(worker + ": " + newNote)
}

func TestAFailedDeliveryFallsBackToTheTypedNote(t *testing.T) {
	r := newRig(t)
	r.ch.deliverErr = errors.New("disk full")
	r.turnEnded(worker)

	r.message(worker, "Please rebase.")

	r.wantTyped(worker + ": " + newNote)
	if got := r.unread(worker); len(got) != 1 {
		t.Fatalf("unread %+v", got)
	}
}

func TestABusySessionWithAHookGetsItsMessageQueuedAndNeverTyped(t *testing.T) {
	r := newRig(t)
	r.ch.canDeliver = true
	r.turnEnded(worker)
	r.d.Busy(worker)

	r.message(worker, "Please rebase.")
	r.advance(time.Minute)
	r.tick(worker)

	if want := []string{worker + ": From lead:\nPlease rebase.\n[sfy-id 000001]"}; !slices.Equal(r.ch.delivered, want) {
		t.Fatalf("delivered %q, want %q", r.ch.delivered, want)
	}
	r.wantNothingTyped()
}

func TestABusySessionWithoutAHookGetsNothingTypedUntilItsTurnEnds(t *testing.T) {
	r := newRig(t)
	r.turnEnded(worker)
	r.d.Busy(worker)

	r.message(worker, "Please rebase.")
	r.advance(time.Minute)
	r.tick(worker)
	r.wantNothingTyped()

	r.turnEnded(worker)
	r.wantTyped(worker + ": " + newNote)
}

func TestANoteStaysQueuedAfterTheGraceWhileTheTurnRuns(t *testing.T) {
	r := newRig(t)
	r.ch.canDeliver = true
	r.turnEnded(worker)
	r.message(worker, "Please rebase.")
	r.d.Busy(worker)

	r.advance(time.Minute)
	r.tick(worker)

	r.wantNothingTyped()
}

func TestTheTurnEndGivesTheHookAFreshGraceBeforeTheNoteIsTyped(t *testing.T) {
	r := newRig(t)
	r.ch.canDeliver = true
	r.turnEnded(worker)
	r.d.Busy(worker)
	r.message(worker, "Please rebase.")
	r.advance(time.Minute)
	r.turnEnded(worker)

	r.tick(worker)
	if len(r.panes.sent) != 0 {
		t.Fatalf("typed %q before the grace ended", r.panes.sent)
	}
	r.advance(5 * time.Second)
	r.tick(worker)

	r.wantTyped(worker + ": " + newNote)
}

func TestTheNoteFallbackWaitsForTheConfiguredGrace(t *testing.T) {
	cases := []struct {
		name    string
		elapsed time.Duration
		typed   bool
	}{
		{"not yet", 9*time.Minute + 59*time.Second, false},
		{"reached", 10 * time.Minute, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRigWith(t, 10*time.Minute, true)
			r.ch.canDeliver = true
			r.turnEnded(worker)
			r.message(worker, "Please rebase.")

			r.advance(c.elapsed)
			r.tick(worker)

			if got := len(r.panes.sent) > 0; got != c.typed {
				t.Fatalf("typed %q, want typed %v", r.panes.sent, c.typed)
			}
		})
	}
}

func TestABurstOfMessagesToASessionThatWaitsIsDeliveredOnceEach(t *testing.T) {
	r := newRig(t)
	r.ch.canDeliver = true
	r.turnEnded(worker)

	for _, body := range []string{"one", "two", "three"} {
		r.message(worker, body)
	}

	want := []string{worker + ": From lead:\none\n[sfy-id 000001]", worker + ": From lead:\ntwo\n[sfy-id 000002]", worker + ": From lead:\nthree\n[sfy-id 000003]"}
	if !slices.Equal(r.ch.delivered, want) || len(r.panes.sent) != 0 {
		t.Fatalf("delivered %q, typed %q", r.ch.delivered, r.panes.sent)
	}
}

func TestABurstOfMessagesToABusySessionIsDeliveredOnceEach(t *testing.T) {
	r := newRig(t)
	r.ch.canDeliver = true
	r.turnEnded(worker)
	r.d.Busy(worker)

	for _, body := range []string{"one", "two", "three"} {
		r.message(worker, body)
	}
	r.advance(time.Minute)
	r.tick(worker)

	want := []string{worker + ": From lead:\none\n[sfy-id 000001]", worker + ": From lead:\ntwo\n[sfy-id 000002]", worker + ": From lead:\nthree\n[sfy-id 000003]"}
	if !slices.Equal(r.ch.delivered, want) || len(r.panes.sent) != 0 {
		t.Fatalf("delivered %q, typed %q", r.ch.delivered, r.panes.sent)
	}
}

func TestARegisteredLeadKeepsTheTypedNote(t *testing.T) {
	r := newRig(t)
	r.ch.canDeliver = true
	r.regist = true
	r.turnEnded("lead")

	r.message("lead", "hi")

	if len(r.ch.delivered) != 0 {
		t.Fatalf("delivered %q", r.ch.delivered)
	}
	r.wantTyped("lead: " + newNote)
}

func TestAMessageToASessionThatWaitsTypesTheNoteOnce(t *testing.T) {
	r := newRig(t)
	r.turnEnded("lead")

	r.message("lead", "one")
	r.message("lead", "two")

	r.wantTyped("lead: " + newNote)
}

func TestAMessageToABusySessionTypesNothing(t *testing.T) {
	r := newRig(t)

	r.message("lead", "one")

	r.wantNothingTyped()
}

func TestTickResendsTheNoteAfterResendAndNotBefore(t *testing.T) {
	r := newRig(t)
	r.turnEnded("lead")
	r.message("lead", "one")

	r.advance(4 * time.Minute)
	r.tick("lead")
	before := len(r.panes.sent)
	r.advance(time.Minute)
	r.tick("lead")

	if before != 1 || len(r.panes.sent) != 2 || r.panes.sent[1] != "lead: "+newNote {
		t.Fatalf("before %d, typed %q", before, r.panes.sent)
	}
}

func TestTickDoesNotResendToASessionThatReadItsMessages(t *testing.T) {
	r := newRig(t)
	r.turnEnded("lead")
	r.message("lead", "one")
	if _, err := r.d.Inbox("lead"); err != nil {
		t.Fatal(err)
	}

	r.advance(time.Hour)
	r.tick("lead")

	if len(r.panes.sent) != 1 {
		t.Fatalf("typed %q", r.panes.sent)
	}
}

func TestAFreshDeliveryResendsAnUnreadNoteAfterResend(t *testing.T) {
	r := newRig(t)
	r.store("lead", "one")
	r.advance(5 * time.Minute)

	r.tick("lead")

	r.wantTyped("lead: " + newNote)
	if got := r.unread("lead"); len(got) != 1 {
		t.Fatalf("unread %+v", got)
	}
}

func TestTickDoesNotResendToLeadWhenItsSessionIsGone(t *testing.T) {
	r := newRig(t)
	r.store("lead", "one")
	r.panes.dead = map[string]bool{"lead": true}
	r.advance(time.Hour)

	r.tick("lead")

	r.wantNothingTyped()
}

// sfy's record of the lead may point at another session while the lead runs, so its messages still go to the note file.
func TestAMessageToALeadThatIsNotAliveGoesToItsHookWithNoKeysTyped(t *testing.T) {
	r := newRig(t)
	r.ch.canDeliver = true
	r.turnEnded("lead")
	r.panes.dead = map[string]bool{"lead": true}

	r.message("lead", "one")
	r.advance(5 * time.Minute)
	r.tick("lead")
	r.message("lead", "two")

	if want := []string{"000001", "000002"}; !slices.Equal(r.ch.pending["lead"], want) {
		t.Fatalf("queued %q, want %q", r.ch.pending["lead"], want)
	}
	if n := strings.Count(r.log.String(), "messages queued in the note file of lead: lead not alive"); n != 2 {
		t.Fatalf("log %q", r.log.String())
	}

	r.hookTakes("lead")
	r.tick("lead")

	r.wantNothingTyped()
	if len(r.unread("lead")) != 0 || !strings.Contains(r.log.String(), "messages taken by the hook of lead") {
		t.Fatalf("log %q", r.log.String())
	}
}

func TestANoteToAGoneSessionDeliversNothingAndLeavesTheMessageUnread(t *testing.T) {
	r := newRig(t)
	r.ch.canDeliver = true
	r.turnEnded(worker)
	r.panes.dead = map[string]bool{worker: true}

	r.message(worker, "change it")

	if len(r.ch.delivered) != 0 || len(r.panes.sent) != 0 {
		t.Fatalf("delivered %q, typed %q", r.ch.delivered, r.panes.sent)
	}
	if got := r.unread(worker); len(got) != 1 {
		t.Fatalf("unread %+v", got)
	}
}

func TestTheLogNamesEachNoteItTypesAndWhyItWasTyped(t *testing.T) {
	r := newRig(t)
	r.turnEnded("lead")
	r.message("lead", "one")
	r.advance(5 * time.Minute)
	r.tick("lead")

	lines := strings.Split(strings.TrimSpace(r.log.String()), "\n")
	want := []string{"note typed to lead: new message", "note typed to lead: resend"}
	if !slices.Equal(lines, want) {
		t.Fatalf("log %q, want %q", lines, want)
	}
}

func TestAGoneSessionIsNamedOnceInTheLog(t *testing.T) {
	r := newRig(t)
	r.store("lead", "one")
	r.panes.dead = map[string]bool{"lead": true}

	r.tick("lead")
	r.tick("lead")

	if n := strings.Count(r.log.String(), "note skipped for lead: its session is not alive"); n != 1 {
		t.Fatalf("log %q", r.log.String())
	}
}

func TestIdleTypesTheNoteForUnreadMail(t *testing.T) {
	r := newRig(t)
	r.store(worker, "hi")

	r.idle(worker)

	r.wantTyped(worker + ": " + newNote)
}

func TestIdleWithoutUnreadMailTypesNothing(t *testing.T) {
	r := newRig(t)

	r.idle(worker)

	r.wantNothingTyped()
}

// An agent that cannot read its inbox ends each turn with the same unread message.
// Each turn end must not type the note again.
func TestTurnEndsWithTheSameUnreadMessageTypeOneNote(t *testing.T) {
	r := newRig(t)
	r.store(worker, "hi")

	for range 5 {
		r.turnEnded(worker)
		r.idle(worker)
	}

	r.wantTyped(worker + ": " + newNote)
}

func TestASecondMessageAfterTheNoteBringsOneMoreNote(t *testing.T) {
	r := newRig(t)
	r.store(worker, "one")
	r.turnEnded(worker)
	r.turnEnded(worker)

	r.store(worker, "two")
	for range 3 {
		r.turnEnded(worker)
	}

	if len(r.panes.sent) != 2 {
		t.Fatalf("typed %q", r.panes.sent)
	}
}

func TestTheResendStillFiresForAMessageThatStaysUnreadAfterTurnEnds(t *testing.T) {
	r := newRig(t)
	r.store(worker, "hi")
	r.turnEnded(worker)
	r.turnEnded(worker)

	r.advance(5 * time.Minute)
	r.tick(worker)

	if len(r.panes.sent) != 2 {
		t.Fatalf("typed %q", r.panes.sent)
	}
}

func TestAMessageMidTurnTypesOneNoteAtTheTurnEnd(t *testing.T) {
	r := newRig(t)
	r.store(worker, "hi")
	r.wantNothingTyped()

	for range 3 {
		r.turnEnded(worker)
	}

	r.wantTyped(worker + ": " + newNote)
}

func TestASessionAtAPermissionPromptGetsNoResendBecauseItIsBusy(t *testing.T) {
	r := newRig(t)
	r.store("lead", "hello")
	r.d.Prompted("lead")

	r.advance(5 * time.Minute)
	r.tick("lead")

	r.wantNothingTyped()
}

func TestTurnEndedForASessionThatDoesNotRunRecordsTheWaitAndTypesNothing(t *testing.T) {
	r := newRig(t)
	r.store(worker, "hi")
	r.norun[worker] = true

	if err := r.d.TurnEnded(worker, reminderText); err != nil {
		t.Fatal(err)
	}
	r.wantNothingTyped()

	delete(r.norun, worker)
	r.message(worker, "again")
	r.wantTyped(worker + ": " + newNote)
}

func TestIdleForASessionThatDoesNotRunTypesNothing(t *testing.T) {
	r := newRig(t)
	r.store(worker, "hi")
	r.norun[worker] = true

	r.idle(worker)

	r.wantNothingTyped()
}

func TestANoteToABusySessionTypesNothingAndIdleTypesIt(t *testing.T) {
	r := newRig(t)

	outcome, err := r.d.Note("lead", "sfy restarted.")

	if err != nil || outcome != delivery.Held {
		t.Fatalf("outcome %v, err %v", outcome, err)
	}
	r.wantNothingTyped()
	r.idle("lead")
	r.wantTyped(marked("lead: sfy restarted.", 1))
}

func TestANoteToASessionThatWaitsIsTypedAtOnce(t *testing.T) {
	r := newRig(t)
	r.idle("lead")

	outcome, err := r.d.Note("lead", "sfy restarted.")

	if err != nil || outcome != delivery.Given {
		t.Fatalf("outcome %v, err %v", outcome, err)
	}
	r.wantTyped(marked("lead: sfy restarted.", 1))
}

func TestANoteGoesThroughTheChannelWhenItCan(t *testing.T) {
	r := newRig(t)
	r.ch.canDeliver = true

	outcome, err := r.d.Note("lead", "sfy restarted.")

	if err != nil || outcome != delivery.Given || !slices.Equal(r.ch.delivered, []string{marked("lead: sfy restarted.", 1)}) {
		t.Fatalf("outcome %v, err %v, delivered %q", outcome, err, r.ch.delivered)
	}
	r.wantNothingTyped()
}

func TestANoteToARegisteredBusyLeadWaitsEvenWhenTheChannelCanDeliver(t *testing.T) {
	r := newRig(t)
	r.ch.canDeliver = true
	r.regist = true
	r.d.Busy("lead")

	outcome, err := r.d.Note("lead", "sfy restarted.")

	if err != nil || outcome != delivery.Held || len(r.ch.delivered) != 0 {
		t.Fatalf("outcome %v, err %v, delivered %q", outcome, err, r.ch.delivered)
	}
	r.wantNothingTyped()
	r.idle("lead")
	r.wantTyped(marked("lead: sfy restarted.", 1))
}

func TestAHeldNoteIsTypedOnceOverTwoTurnEnds(t *testing.T) {
	r := newRig(t)
	if _, err := r.d.Note("lead", "sfy restarted."); err != nil {
		t.Fatal(err)
	}

	r.turnEnded("lead")
	r.turnEnded("lead")

	r.wantTyped(marked("lead: sfy restarted.", 1))
}

func TestAHeldNoteIsTypedAfterResendWhenNoHookCame(t *testing.T) {
	r := newRig(t)
	if _, err := r.d.Note("lead", "sfy restarted."); err != nil {
		t.Fatal(err)
	}
	r.advance(4 * time.Minute)
	r.tick("lead")
	r.wantNothingTyped()

	r.advance(time.Minute)
	r.tick("lead")
	r.advance(10 * time.Minute)
	r.tick("lead")

	r.wantTyped(marked("lead: sfy restarted.", 1))
}

func TestAHeldNoteSurvivesARestart(t *testing.T) {
	r := newRig(t)
	r.d.Working(worker)
	for _, text := range []string{"one", "two"} {
		_, err := r.d.Note(worker, text)
		if err != nil {
			t.Fatalf("Note: %s", err)
		}
	}
	r.restart()

	// A stop of sfy hands over the operator's texts only, so the notes stay.
	err := r.d.HandOverTexts(worker, func(text string) error {
		t.Errorf("handed over %q", text)
		return nil
	})
	if err != nil {
		t.Fatalf("HandOverTexts: %s", err)
	}
	r.turnEnded(worker)

	r.wantTyped(marked(worker+": one", 1), marked(worker+": two", 2))
}

// The resend time counts from when sfy made the note, so a restart does not start the wait again.
func TestAHeldNoteWaitsTheResendTimeAfterARestart(t *testing.T) {
	r := newRig(t)
	_, err := r.d.Note("lead", "sfy restarted.")
	if err != nil {
		t.Fatalf("Note: %s", err)
	}
	r.advance(4 * time.Minute)
	r.restart()
	r.tick("lead")
	r.wantNothingTyped()

	r.advance(time.Minute)
	r.tick("lead")

	r.wantTyped(marked("lead: sfy restarted.", 1))
}

func TestAHeldNoteNeverReachesASessionThatAHookReportedBusy(t *testing.T) {
	r := newRig(t)
	if _, err := r.d.Note("lead", "sfy restarted."); err != nil {
		t.Fatal(err)
	}
	r.d.Busy("lead")
	r.advance(30 * time.Minute)

	r.tick("lead")

	r.wantNothingTyped()
	r.turnEnded("lead")
	r.wantTyped(marked("lead: sfy restarted.", 1))
}

func TestANoteIsNotHeldForADeadSession(t *testing.T) {
	r := newRig(t)
	r.panes.dead = map[string]bool{"lead": true}

	outcome, err := r.d.Note("lead", "sfy restarted.")
	r.advance(10 * time.Minute)
	r.tick("lead")

	if err != nil || outcome != delivery.Skipped {
		t.Fatalf("outcome %v, err %v", outcome, err)
	}
	r.wantNothingTyped()
}

func TestAHeldNoteIsNotTypedForADeadSession(t *testing.T) {
	r := newRig(t)
	if _, err := r.d.Note("lead", "sfy restarted."); err != nil {
		t.Fatal(err)
	}
	r.panes.dead = map[string]bool{"lead": true}
	r.advance(10 * time.Minute)

	r.tick("lead")

	r.wantNothingTyped()
}

func TestForgetDropsAHeldNote(t *testing.T) {
	r := newRig(t)
	if _, err := r.d.Note(worker, "Read the new prompt."); err != nil {
		t.Fatal(err)
	}

	r.d.Forget(worker)
	r.turnEnded(worker)

	r.wantNothingTyped()
}

func TestForgetKeepsAHeldText(t *testing.T) {
	r := newRig(t)
	r.d.Prompted("lead")
	if _, err := r.d.Text("lead", "Web: kept"); err != nil {
		t.Fatal(err)
	}

	r.d.Forget("lead")
	r.idle("lead")

	r.wantTypedUnmarked("lead: Web: kept")
}

func TestForgetMakesASessionBusyAgain(t *testing.T) {
	r := newRig(t)
	r.turnEnded(worker)

	r.d.Forget(worker)
	r.message(worker, "hi")

	r.wantNothingTyped()
}

// A session that Holds names gets no new-message note, so its messages wait in the inbox until the hold ends.
func TestAHeldSessionGetsNoNewMessageNote(t *testing.T) {
	r := newRigWith(t, time.Second, false)
	r.held[worker] = true
	r.turnEnded(worker)

	r.message(worker, "Go on.")
	r.advance(10 * time.Minute)
	r.tick(worker)
	r.turnEnded(worker)
	r.idle(worker)

	r.wantNothingTyped()
	if got := r.unread(worker); len(got) != 1 {
		t.Fatalf("unread %+v", got)
	}
}

// firstID is the id of the first message that a rig stores.
const firstID = "000001"

// newSignRig builds a rig whose channel delivers and can tell. The first message and the first typed text have not arrived yet.
func newSignRig(t *testing.T) *rig {
	t.Helper()
	r := newRig(t)
	r.ch.canDeliver, r.ch.canTell = true, true
	r.ch.signs[firstID] = arrival.Sign{State: arrival.NotYet}
	r.ch.signs["note-1"] = arrival.Sign{State: arrival.NotYet}
	return r
}

// hookTakes empties the note file of name and reports the take, as the note hook does.
func (r *rig) hookTakes(name string) {
	r.t.Helper()
	ids := r.ch.take(name)
	if len(ids) == 0 {
		return
	}
	r.d.Took(name, "the text of the note file", ids...)
}

func (r *rig) entries(name string) []store.Text {
	r.t.Helper()
	texts, err := r.st.Texts(name)
	if err != nil {
		r.t.Fatalf("Texts: %s", err)
	}
	return texts
}

// wantEntry checks that name has one stored text, with this state and count of sends.
// An empty state means that name has no stored text.
func (r *rig) wantEntry(name, state string, sends int) {
	r.t.Helper()
	got := r.entries(name)
	if state == "" && len(got) == 0 {
		return
	}
	if len(got) != 1 || got[0].State != state || got[0].Sends != sends {
		r.t.Fatalf("entries %+v, want one %s with %d sends", got, state, sends)
	}
}

func TestATakenTextWithoutASignIsSentAgain(t *testing.T) {
	cases := []struct {
		name string
		// firstSend ends after the hook took the message once.
		firstSend func(r *rig)
	}{
		{name: "busy session", firstSend: func(r *rig) {
			r.d.Busy(worker)
			r.message(worker, "Please rebase.")
			r.hookTakes(worker)
		}},
		{name: "take reaches sfy before the turn end", firstSend: func(r *rig) {
			r.turnEnded(worker)
			r.message(worker, "Please rebase.")
			r.hookTakes(worker)
			r.turnEnded(worker)
		}},
		{name: "unrelated turn within a minute", firstSend: func(r *rig) {
			r.turnEnded(worker)
			r.message(worker, "Please rebase.")
			r.hookTakes(worker)
			r.advance(30 * time.Second)
			r.d.Busy(worker)
			r.turnEnded(worker)
		}},
		{name: "sfy restarts", firstSend: func(r *rig) {
			r.turnEnded(worker)
			r.message(worker, "Please rebase.")
			r.hookTakes(worker)
			r.restart()
		}},
	}
	first := worker + ": From lead:\nPlease rebase.\n[sfy-id 000001]"
	repeat := worker + ": " + arrival.Repeat + "\nFrom lead:\nPlease rebase.\n[sfy-id 000001]"
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newSignRig(t)
			c.firstSend(r)

			for range 2 {
				r.advance(arrival.Wait)
				r.tick(worker)
				r.hookTakes(worker)
			}
			r.advance(arrival.Wait)
			r.tick(worker)

			if want := []string{first, repeat, repeat}; !slices.Equal(r.ch.delivered, want) {
				t.Fatalf("delivered %q, want %q", r.ch.delivered, want)
			}
			r.wantEntry(worker, "lost", 3)
			if got := r.unread(worker); len(got) != 1 {
				t.Fatalf("unread %+v", got)
			}
		})
	}
}

func TestASignSettlesATakenMessage(t *testing.T) {
	cases := []struct {
		name  string
		state string
		log   string
	}{
		{name: "given", state: "given"},
		{name: "lost", state: "lost", log: "text 000001 to worker-t1 arrived late\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newSignRig(t)
			r.store(worker, "Please rebase.")
			err := r.st.SaveText(store.Text{ID: firstID, To: worker, Kind: "message", State: c.state, Sends: 1, GivenAt: r.now, WaitFrom: r.now, LostAt: r.now})
			if err != nil {
				t.Fatalf("SaveText: %s", err)
			}
			r.ch.signs[firstID] = arrival.Sign{State: arrival.Arrived}

			r.tick(worker)

			if unread, entries := r.unread(worker), r.entries(worker); len(unread)+len(entries) != 0 {
				t.Fatalf("unread %+v, entries %+v", unread, entries)
			}
			if got := r.log.String(); got != c.log {
				t.Fatalf("log %q, want %q", got, c.log)
			}
		})
	}
}

// A text in Claude Code's queue can still arrive, so a second send would repeat it.
func TestAQueuedTextIsNotSentAgain(t *testing.T) {
	// inTheQueue lets 50 minutes pass with a tick every 10 minutes.
	inTheQueue := func(r *rig) {
		for range 5 {
			r.advance(10 * time.Minute)
			r.tick(worker)
		}
	}
	cases := []struct {
		name string
		// wait passes time in which sfy must not send the text, and release ends the hold.
		wait, release func(r *rig)
	}{
		{name: "during a turn", wait: inTheQueue, release: func(r *rig) { r.idle(worker) }},
		{name: "after a restart", wait: func(r *rig) {
			r.restart()
			inTheQueue(r)
		}, release: func(r *rig) { r.turnEnded(worker) }},
		{name: "1 hour", wait: func(r *rig) {
			r.advance(59 * time.Minute)
			r.tick(worker)
		}, release: func(*rig) {}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newSignRig(t)
			r.ch.signs[firstID] = arrival.Sign{State: arrival.NotYet, Hold: true}
			r.d.Busy(worker)
			r.message(worker, "Please rebase.")
			r.hookTakes(worker)

			c.wait(r)
			if len(r.ch.delivered) != 1 {
				t.Fatalf("delivered while the text is queued: %q", r.ch.delivered)
			}
			// A report releases a hold only when it comes after the last check that held the text.
			r.advance(time.Second)
			c.release(r)
			r.advance(arrival.Wait)
			r.tick(worker)

			if len(r.ch.delivered) != 2 {
				t.Fatalf("delivered %q, want a repeat", r.ch.delivered)
			}
		})
	}
}

// sfy inbox prints an answer that the model may never get, so only a sign marks a printed message read.
func TestAnInboxAnswerStaysUnreadUntilItArrives(t *testing.T) {
	notYet, arrived := arrival.Sign{State: arrival.NotYet}, arrival.Sign{State: arrival.Arrived}
	cases := []struct {
		name string
		// signs are the signs of the two printed messages.
		signs [2]arrival.Sign
		// unread is how many messages stay unread, and are sent again.
		unread int
	}{
		{name: "nobody reads", signs: [2]arrival.Sign{notYet, notYet}, unread: 2},
		{name: "arrived", signs: [2]arrival.Sign{arrived, arrived}},
		// The provider ignores a subagent's records, so its answer gives no sign.
		{name: "subagent", signs: [2]arrival.Sign{notYet, notYet}, unread: 2},
		// A long answer reaches the model as a preview, which holds only the first mark.
		{name: "cut to a preview", signs: [2]arrival.Sign{arrived, notYet}, unread: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newSignRig(t)
			r.ch.signs[firstID], r.ch.signs["000002"] = c.signs[0], c.signs[1]
			r.d.Busy(worker)
			r.store(worker, "Please rebase.")
			r.store(worker, "Then push.")

			// A second answer before the sign counts no second send.
			for range 2 {
				if _, err := r.d.Inbox(worker); err != nil {
					t.Fatalf("Inbox: %s", err)
				}
			}
			printed := r.unread(worker)
			r.advance(arrival.Wait)
			r.tick(worker)

			if len(printed) != 2 {
				t.Fatalf("unread after the answer: %+v", printed)
			}
			unread, sentAgain := r.unread(worker), len(r.ch.delivered)
			if len(unread) != c.unread || sentAgain != c.unread {
				t.Fatalf("unread %+v, sent again %q, want %d of each", unread, r.ch.delivered, c.unread)
			}
			for _, e := range r.entries(worker) {
				if e.Sends != 1 {
					t.Fatalf("entry %+v, want 1 send", e)
				}
			}
		})
	}
}

// An earlier sfy up leaves files in the lead's session folder, so the provider may claim that it can tell.
func TestARegisteredLeadReadsItsInboxAtOnce(t *testing.T) {
	r := newSignRig(t)
	r.regist = true
	r.store("lead", "Please rebase.")

	if _, err := r.d.Inbox("lead"); err != nil {
		t.Fatalf("Inbox: %s", err)
	}

	if unread, entries := r.unread("lead"), r.entries("lead"); len(unread)+len(entries) != 0 {
		t.Fatalf("unread %+v, entries %+v", unread, entries)
	}
}

func TestARegisteredLeadKeepsNoTypedNote(t *testing.T) {
	r := newSignRig(t)
	r.regist = true
	r.turnEnded("lead")

	if _, err := r.d.Note("lead", "Please report."); err != nil {
		t.Fatalf("Note: %s", err)
	}

	if entries := r.entries("lead"); len(r.panes.sent) != 1 || len(entries) != 0 {
		t.Fatalf("typed %q, entries %+v, want the note typed and no entry", r.panes.sent, entries)
	}
}

func TestAProviderThatCannotTellKeepsTodaysTake(t *testing.T) {
	r := newSignRig(t)
	r.ch.canTell = false
	r.turnEnded(worker)
	r.message(worker, "Please rebase.")
	r.hookTakes(worker)

	r.advance(time.Hour)
	r.tick(worker)

	r.wantTyped(worker + ": the text of the note file")
	if got := r.entries(worker); len(got) != 0 || len(r.ch.delivered) != 1 {
		t.Fatalf("entries %+v, delivered %q", got, r.ch.delivered)
	}
	if got := r.unread(worker); len(got) != 0 {
		t.Fatalf("unread after the take: %+v", got)
	}
}

// A hook that dies, or a report that sfy does not get, leaves a drained note file as the only trace of the send.
func TestAQueuedMessageBecomesGivenWhenTheFileIsEmpty(t *testing.T) {
	// drain empties the note file and reports nothing.
	drain := func(r *rig) { r.ch.take(worker) }
	// repeatQueued ends with a repeat of the message in the note file.
	repeatQueued := func(r *rig) {
		r.hookTakes(worker)
		r.advance(arrival.Wait)
		r.tick(worker)
	}
	cases := []struct {
		name string
		run  func(r *rig)
		// delivered counts the texts of the note file.
		delivered, unread int
		// state is empty when sfy keeps no entry.
		state string
		sends int
	}{
		{name: "first delivery, hook drains and dies", run: func(r *rig) {
			r.wantEntry(worker, "queued", 0)
			drain(r)
			r.tick(worker)
		}, delivered: 1, unread: 1, state: "given", sends: 1},
		{name: "repeat, hook drains and dies", run: func(r *rig) {
			repeatQueued(r)
			drain(r)
			r.tick(worker)
			r.wantEntry(worker, "given", 2)
			r.advance(arrival.Wait)
			r.tick(worker)
		}, delivered: 3, unread: 1, state: "queued", sends: 2},
		{name: "take report lost while sfy is down", run: func(r *rig) {
			drain(r)
			r.restart()
			r.ch.signs[firstID] = arrival.Sign{State: arrival.Arrived}
			r.tick(worker)
			r.advance(arrival.Wait)
			r.tick(worker)
		}, delivered: 1},
		{name: "file removed by a new start", run: func(r *rig) {
			drain(r)
			r.d.Forget(worker)
			r.tick(worker)
			r.wantEntry(worker, "given", 1)
			r.advance(arrival.Wait)
			r.tick(worker)
		}, delivered: 2, unread: 1, state: "queued", sends: 1},
		{name: "file still holds text", run: func(r *rig) {
			repeatQueued(r)
			r.advance(arrival.Wait)
			r.tick(worker)
		}, delivered: 2, unread: 1, state: "queued", sends: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newSignRig(t)
			r.d.Busy(worker)
			r.message(worker, "Please rebase.")

			c.run(r)

			if unread := r.unread(worker); len(r.ch.delivered) != c.delivered || len(unread) != c.unread {
				t.Fatalf("delivered %q, unread %+v", r.ch.delivered, unread)
			}
			r.wantEntry(worker, c.state, c.sends)
		})
	}
}

func TestATickBetweenDrainAndTakeCountsOneGive(t *testing.T) {
	r := newSignRig(t)
	r.d.Busy(worker)
	r.message(worker, "Please rebase.")
	ids := r.ch.take(worker)

	r.tick(worker)
	r.wantEntry(worker, "given", 1)
	r.d.Took(worker, "the text of the note file", ids...)

	r.wantEntry(worker, "given", 1)
}

func TestARepeatKeepsItsEntry(t *testing.T) {
	r := newSignRig(t)
	r.d.Busy(worker)
	r.message(worker, "Please rebase.")
	r.hookTakes(worker)

	for range 2 {
		r.advance(arrival.Wait)
		r.tick(worker)
		r.hookTakes(worker)
	}
	// A second report of one take counts no send.
	r.d.Took(worker, "the text of the note file", firstID)

	r.wantEntry(worker, "given", 3)
	r.advance(arrival.Wait)
	r.tick(worker)
	r.wantEntry(worker, "lost", 3)
}

func TestTheGivesStayAtTheLimit(t *testing.T) {
	// takenOnce ends after the hook took one message to a busy worker.
	takenOnce := func(r *rig) {
		r.d.Busy(worker)
		r.message(worker, "Please rebase.")
		r.hookTakes(worker)
	}
	// noChannel is takenOnce, after which the channel delivers nothing and the session is as then leaves it.
	noChannel := func(then func(r *rig)) func(r *rig) {
		return func(r *rig) {
			takenOnce(r)
			r.turnEnded(worker)
			then(r)
			r.ch.canDeliver = false
		}
	}
	// A limit is far behind after 3 hours. A repeat that has no way in is tried at each tick, so 10 minutes show that it waits.
	const long, short = 3 * time.Hour, 10 * time.Minute
	cases := []struct {
		name  string
		to    string
		setUp func(r *rig)
		run   time.Duration
		// delivered counts the texts of the note file, and typed counts the typed new-message notes.
		delivered, typed int
		state            string
		sends            int
	}{
		{name: "with a channel", to: worker, setUp: takenOnce, run: long, delivered: 3, state: "lost", sends: 3},
		{name: "without a channel", to: worker, setUp: noChannel(func(*rig) {}), run: long, delivered: 1, typed: 2, state: "lost", sends: 3},
		{name: "lead not alive", to: "lead", setUp: func(r *rig) {
			r.panes.dead = map[string]bool{"lead": true}
			r.message("lead", "Please rebase.")
			r.hookTakes("lead")
		}, run: long, delivered: 3, state: "lost", sends: 3},
		{name: "open dialog", to: worker, setUp: noChannel(func(r *rig) { r.d.Prompted(worker) }), run: short, delivered: 1, state: "given", sends: 1},
		{name: "starting session", to: worker, setUp: noChannel(func(r *rig) { r.d.Starting(worker) }), run: short, delivered: 1, state: "given", sends: 1},
		{name: "busy session", to: worker, setUp: noChannel(func(r *rig) { r.d.Busy(worker) }), run: short, delivered: 1, state: "given", sends: 1},
		{name: "held notes", to: worker, setUp: func(r *rig) {
			takenOnce(r)
			r.held[worker] = true
		}, run: short, delivered: 1, state: "given", sends: 1},
		{name: "gone session", to: worker, setUp: func(r *rig) {
			takenOnce(r)
			r.panes.dead = map[string]bool{worker: true}
		}, run: short, delivered: 1, state: "given", sends: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Each row writes to its store at many ticks, so the rows run at once.
			t.Parallel()
			r := newSignRig(t)
			c.setUp(r)

			for range c.run / (30 * time.Second) {
				r.advance(30 * time.Second)
				r.tick(c.to)
				r.hookTakes(c.to)
			}

			typed := slices.Repeat([]string{c.to + ": " + newNote}, c.typed)
			if !slices.Equal(r.panes.sent, typed) || len(r.ch.delivered) != c.delivered {
				t.Fatalf("typed %q, delivered %q", r.panes.sent, r.ch.delivered)
			}
			r.wantEntry(c.to, c.state, c.sends)
			lost := 0
			if c.state == "lost" {
				lost = 1
			}
			if got := strings.Count(r.log.String(), "did not arrive after 3 sends"); got != lost {
				t.Fatalf("log %q", r.log.String())
			}
		})
	}
}

// A failed send of a repeat's note counts no send, and a later send makes sfy inbox show the repeat line.
func TestAFailedSendOfARepeatCountsNoSend(t *testing.T) {
	r := newSignRig(t)
	r.d.Busy(worker)
	r.message(worker, "Please rebase.")
	r.hookTakes(worker)
	r.turnEnded(worker)
	r.ch.canDeliver = false
	r.panes.sendErr = errors.New("no pane")
	r.advance(arrival.Wait)
	err := r.d.Tick([]string{worker})
	if err == nil {
		t.Fatal("Tick hides the failed send")
	}
	r.wantEntry(worker, "given", 1)
	r.panes.sendErr = nil

	r.tick(worker)

	r.wantTyped(worker + ": " + newNote)
	r.wantEntry(worker, "given", 2)
	out, err := r.d.Inbox(worker)
	if err != nil {
		t.Fatalf("Inbox: %s", err)
	}
	if want := arrival.Repeat + "\nFrom lead:\nPlease rebase.\n[sfy-id 000001]\n\n"; out != want {
		t.Fatalf("inbox %q, want %q", out, want)
	}
}

// The hook prints only unread messages, so a repeat that waits in the note file must stay unread.
func TestAQueuedRepeatThatSfyCannotTellAboutStaysUnread(t *testing.T) {
	r := newSignRig(t)
	r.d.Busy(worker)
	r.message(worker, "Please rebase.")
	r.hookTakes(worker)
	r.advance(arrival.Wait)
	r.tick(worker)
	r.ch.signs[firstID] = arrival.Sign{State: arrival.CannotTell, Why: "no transcript"}

	r.advance(arrival.Wait)
	r.tick(worker)

	r.wantEntry(worker, "queued", 1)
	if got := r.unread(worker); len(got) != 1 || !r.ch.Pending(worker) {
		t.Fatalf("unread %+v, pending %v", got, r.ch.Pending(worker))
	}
}

func TestAGivenTextThatSfyCannotTellAboutCountsAsDelivered(t *testing.T) {
	r := newSignRig(t)
	r.d.Busy(worker)
	r.store(worker, "one")
	r.store(worker, "two")
	// No mark of the take reaches the inbox, so only the fallback can mark the messages read.
	r.d.Took(worker, "both", "000001", "000002")
	r.ch.signs[firstID] = arrival.Sign{State: arrival.CannotTell, Why: "no transcript"}
	r.ch.signs["000002"] = arrival.Sign{State: arrival.CannotTell, Why: "no transcript"}

	r.tick(worker)

	if unread, entries := r.unread(worker), r.entries(worker); len(unread)+len(entries) != 0 {
		t.Fatalf("unread %+v, entries %+v", unread, entries)
	}
	want := "sfy cannot tell whether texts reach worker-t1: no transcript. It counts each given text as delivered.\n"
	if got := r.log.String(); got != want {
		t.Fatalf("log %q, want %q", got, want)
	}
}

func TestAStartKeepsTheOpenMessages(t *testing.T) {
	// taken ends after the hook took the message once and reported it, so the message is given.
	taken := func(r *rig) {
		r.turnEnded(worker)
		r.message(worker, "Please rebase.")
		r.hookTakes(worker)
	}
	cases := []struct {
		name string
		// run starts the session anew somewhere on the way.
		run func(r *rig)
		// delivered counts the texts of the note file.
		delivered, unread int
		// state is empty when sfy keeps no entry.
		state string
		sends int
	}{
		{name: "new conversation", run: func(r *rig) {
			taken(r)
			r.d.Forget(worker)
			r.advance(arrival.Wait)
			r.tick(worker)
			r.hookTakes(worker)
		}, delivered: 2, unread: 1, state: "given", sends: 1},
		{name: "resume", run: func(r *rig) {
			taken(r)
			r.d.Forget(worker)
			r.ch.signs[firstID] = arrival.Sign{State: arrival.Arrived}
			r.advance(arrival.Wait)
			r.tick(worker)
		}, delivered: 1},
		{name: "lost before the start", run: func(r *rig) {
			r.store(worker, "Please rebase.")
			err := r.st.SaveText(store.Text{ID: firstID, To: worker, Kind: "message", State: "lost", Sends: 3, GivenAt: r.now, WaitFrom: r.now, LostAt: r.now})
			if err != nil {
				r.t.Fatalf("SaveText: %s", err)
			}
			r.d.Forget(worker)
			r.tick(worker)
		}, delivered: 1, unread: 1, state: "queued"},
		{name: "died, then woken", run: func(r *rig) {
			r.turnEnded(worker)
			r.message(worker, "Please rebase.")
			// The hook reports the take and leaves the message unread.
			r.d.Took(worker, "the text of the note file", firstID)
			r.panes.dead = map[string]bool{worker: true}
			r.advance(arrival.Wait)
			r.tick(worker)
			r.d.Forget(worker)
		}, delivered: 1, unread: 1, state: "given"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newSignRig(t)

			c.run(r)

			if unread := r.unread(worker); len(r.ch.delivered) != c.delivered || len(unread) != c.unread {
				t.Fatalf("delivered %q, unread %+v", r.ch.delivered, unread)
			}
			r.wantEntry(worker, c.state, c.sends)
		})
	}
}

func TestATrackedTakeIsNotTyped(t *testing.T) {
	cases := []struct {
		name string
		sign arrival.State
		// delivered counts the texts of the note file.
		delivered int
	}{
		{name: "not yet arrived", sign: arrival.NotYet, delivered: 2},
		// The first tick settles the message, so no stored text is left when the take gets due.
		{name: "arrived before the take is due", sign: arrival.Arrived, delivered: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newSignRig(t)
			r.ch.signs[firstID] = arrival.Sign{State: c.sign}
			r.turnEnded(worker)
			r.message(worker, "Please rebase.")
			r.hookTakes(worker)

			r.advance(5 * time.Second)
			r.tick(worker)
			r.advance(time.Minute)
			r.tick(worker)

			r.wantNothingTyped()
			// The take started no turn, so the session does not count as running one.
			if r.d.RunsTurn(worker) {
				t.Fatal("the session still runs a turn")
			}
			r.advance(arrival.Wait - time.Minute)
			r.tick(worker)
			if len(r.ch.delivered) != c.delivered {
				t.Fatalf("delivered %q, want %d texts", r.ch.delivered, c.delivered)
			}
		})
	}
}

func TestACannotTellSignKeepsTheTypedFallback(t *testing.T) {
	cases := []struct {
		name string
		// signs holds one sign for each message of the take.
		signs []arrival.State
		// unread counts the messages that stay unread.
		unread int
	}{
		{name: "one message", signs: []arrival.State{arrival.CannotTell}},
		{name: "one of two messages", signs: []arrival.State{arrival.NotYet, arrival.CannotTell}, unread: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newSignRig(t)
			r.turnEnded(worker)
			var ids []string
			for i, state := range c.signs {
				r.store(worker, "Please rebase.")
				id := fmt.Sprintf("%06d", i+1)
				ids = append(ids, id)
				r.ch.signs[id] = arrival.Sign{State: state}
			}
			// The messages stay unread at the take, so only the fallback marks them read.
			r.d.Took(worker, "the taken text", ids...)

			r.tick(worker)
			if unread := r.unread(worker); len(unread) != c.unread {
				t.Fatalf("unread %+v", unread)
			}
			r.advance(time.Minute)
			r.tick(worker)
			r.tick(worker)

			r.wantTyped(worker + ": the taken text")
		})
	}
}

// After 3 lost texts in a row, a given text counts as delivered while sfy still looks for its sign.
func TestTheGuardOfLostTexts(t *testing.T) {
	const fourthID, fifthID = "000004", "000005"
	// lose makes the messages with ids lost, to a worker that runs a turn.
	lose := func(r *rig, ids ...string) {
		r.d.Busy(worker)
		for _, id := range ids {
			r.ch.signs[id] = arrival.Sign{State: arrival.NotYet}
			r.message(worker, "Please rebase.")
		}
		r.hookTakes(worker)
		for range arrival.MaxSends {
			r.advance(arrival.Wait)
			r.tick(worker)
			r.hookTakes(worker)
		}
	}
	// takeOne gives a new message with id to the worker, which waits for input.
	takeOne := func(r *rig, id string) {
		r.ch.signs[id] = arrival.Sign{State: arrival.NotYet}
		r.turnEnded(worker)
		r.message(worker, "Please rebase.")
		r.hookTakes(worker)
	}
	// guarded ends with three lost messages and a fourth one that the hook took.
	guarded := func(r *rig) {
		lose(r, "000001", "000002", "000003")
		takeOne(r, fourthID)
	}
	const (
		on      = "sfy saw no text arrive at worker-t1 after 3 lost texts, so it counts given texts as delivered\n"
		arrived = "text 000004 arrived at worker-t1, so sfy waits for signs again\n"
		started = "worker-t1 starts anew, so sfy waits for signs again\n"
	)
	cases := []struct {
		name string
		run  func(r *rig)
		// log holds the lines about the guard, and unread counts the unread messages.
		log    []string
		unread int
		// entry is the state of the newest message that has an entry besides the three lost ones, and empty for none.
		entry   string
		guarded bool
	}{
		{name: "three lost texts", run: func(r *rig) {
			guarded(r)
			delivered := len(r.ch.delivered)
			// The take started no turn, so sfy types it as it does without a sign to wait for.
			r.advance(time.Minute)
			r.tick(worker)
			r.wantTyped(worker + ": the text of the note file")
			r.advance(time.Hour)
			r.tick(worker)
			if len(r.ch.delivered) != delivered {
				r.t.Fatalf("delivered again: %q", r.ch.delivered[delivered:])
			}
		}, log: []string{on}, unread: 3, entry: "given", guarded: true},
		{name: "a guarded text arrives", run: func(r *rig) {
			guarded(r)
			r.ch.signs[fourthID] = arrival.Sign{State: arrival.Arrived}
			r.tick(worker)
			takeOne(r, fifthID)
		}, log: []string{on, arrived}, unread: 4, entry: "given"},
		{name: "a lost text arrives", run: func(r *rig) {
			lose(r, "000001", "000002", "000003")
			r.ch.signs["000001"] = arrival.Sign{State: arrival.Arrived}
			r.tick(worker)
			takeOne(r, fourthID)
		}, log: []string{on, "text 000001 arrived at worker-t1, so sfy waits for signs again\n"}, unread: 3, entry: "given"},
		{name: "a text arrives between the lost ones", run: func(r *rig) {
			lose(r, "000001", "000002")
			r.ch.signs["000003"] = arrival.Sign{State: arrival.Arrived}
			r.message(worker, "Please rebase.")
			r.tick(worker)
			lose(r, fourthID)
		}, unread: 3},
		{name: "a new start", run: func(r *rig) {
			guarded(r)
			r.d.Forget(worker)
			takeOne(r, fifthID)
		}, log: []string{on, started}, unread: 4, entry: "given"},
		{name: "24 hours", run: func(r *rig) {
			guarded(r)
			r.advance(24 * time.Hour)
			r.tick(worker)
		}, log: []string{on}, unread: 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Each row writes to its store many times, so the rows run at once.
			t.Parallel()
			r := newSignRig(t)

			c.run(r)

			var log []string
			for line := range strings.Lines(r.log.String()) {
				if strings.Contains(line, "waits for signs again") || strings.Contains(line, "counts given texts") {
					log = append(log, line)
				}
			}
			if !slices.Equal(log, c.log) {
				t.Fatalf("log %q, want %q", log, c.log)
			}
			if got := r.unread(worker); len(got) != c.unread {
				t.Fatalf("unread %+v", got)
			}
			var newest store.Text
			for _, e := range r.entries(worker) {
				if e.State != "lost" {
					newest = e
				}
			}
			if newest.State != c.entry || newest.Guarded != c.guarded {
				t.Fatalf("entry %+v", newest)
			}
		})
	}
}

// A lost message keeps its entry while it is unread, but another lost text is only kept for a day.
func TestALostTypedTextIsDroppedAfter24Hours(t *testing.T) {
	r := newSignRig(t)
	err := r.st.SaveText(store.Text{ID: firstID, To: "lead", Kind: "typed", State: "lost", Sends: 3, LostAt: r.now})
	if err != nil {
		t.Fatalf("SaveText: %s", err)
	}

	r.advance(24 * time.Hour)
	r.tick("lead")

	r.wantEntry("lead", "", 0)
	if want := "lost typed text 000001 to lead dropped after 24 hours\n"; r.log.String() != want {
		t.Fatalf("log %q, want %q", r.log.String(), want)
	}
}

// summaries lists each stored text of name as its id, state and count of sends.
func (r *rig) summaries(name string) []string {
	r.t.Helper()
	var out []string
	for _, t := range r.entries(name) {
		out = append(out, fmt.Sprintf("%s %s %d", t.ID, t.State, t.Sends))
	}
	return out
}

// goOn gives the worker the plain note "Go on.".
func (r *rig) goOn() {
	r.t.Helper()
	if _, err := r.d.Note(worker, "Go on."); err != nil {
		r.t.Fatalf("Note: %s", err)
	}
}

// A plain note has no inbox file, so only its stored text can send it again.
func TestAPlainNoteWithoutASignIsSentAgain(t *testing.T) {
	const note = worker + ": Go on.\n[sfy-id note-1]"
	const repeat = worker + ": " + arrival.Repeat + "\nGo on.\n[sfy-id note-1]"
	// drained empties the note file with no take report, and then waits for the sign in vain.
	drained := func(r *rig) {
		r.ch.take(worker)
		r.tick(worker)
		r.advance(arrival.Wait)
		r.tick(worker)
	}
	cases := []struct {
		name string
		run  func(r *rig)
		// delivered holds the texts of the note file, and typed the texts of the pane.
		delivered, typed, entries []string
	}{
		{name: "hook dies", run: func(r *rig) {
			r.goOn()
			drained(r)
		}, delivered: []string{note, repeat}, entries: []string{"note-1 queued 1"}},
		{name: "session does not wait", run: func(r *rig) {
			r.goOn()
			r.ch.canDeliver = false
			r.d.Busy(worker)
			drained(r)
			if got, want := r.summaries(worker), []string{"note-1 held 1"}; !slices.Equal(got, want) {
				r.t.Fatalf("entries before the turn end %q, want %q", got, want)
			}
			r.turnEnded(worker)
		}, delivered: []string{note}, typed: []string{repeat}, entries: []string{"note-1 given 2"}},
		{name: "arrives while the repeat is held", run: func(r *rig) {
			r.goOn()
			r.ch.canDeliver = false
			r.d.Busy(worker)
			drained(r)
			r.ch.signs["note-1"] = arrival.Sign{State: arrival.Arrived}
			r.tick(worker)
			r.turnEnded(worker)
		}, delivered: []string{note}},
		{name: "limit", run: func(r *rig) {
			r.goOn()
			for range arrival.MaxSends {
				drained(r)
			}
		}, delivered: []string{note, repeat, repeat}, entries: []string{"note-1 lost 3"}},
		{name: "take shared with a message", run: func(r *rig) {
			r.message(worker, "Please rebase.")
			r.goOn()
			r.hookTakes(worker)
			r.advance(time.Minute)
			r.tick(worker)
			r.advance(arrival.Wait - time.Minute)
			r.tick(worker)
		}, delivered: []string{
			worker + ": From lead:\nPlease rebase.\n[sfy-id 000001]", note,
			worker + ": " + arrival.Repeat + "\nFrom lead:\nPlease rebase.\n[sfy-id 000001]", repeat,
		}, entries: []string{"000001 queued 1", "note-1 queued 1"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newSignRig(t)
			r.ch.signs["note-1"] = arrival.Sign{State: arrival.NotYet}
			r.turnEnded(worker)

			c.run(r)

			if !slices.Equal(r.ch.delivered, c.delivered) {
				t.Fatalf("delivered %q, want %q", r.ch.delivered, c.delivered)
			}
			if !slices.Equal(r.panes.sent, c.typed) {
				t.Fatalf("typed %q, want %q", r.panes.sent, c.typed)
			}
			if got := r.summaries(worker); !slices.Equal(got, c.entries) {
				t.Fatalf("entries %q, want %q", got, c.entries)
			}
		})
	}
}

// A note speaks of the old session, so a start drops it in every state.
func TestAStartDropsTheNotesOfTheOldSession(t *testing.T) {
	cases := []struct {
		name string
		// state is the state of the note before the start.
		state string
		run   func(r *rig)
	}{
		{name: "queued", state: "queued", run: func(r *rig) {
			r.turnEnded(worker)
			r.goOn()
		}},
		{name: "given", state: "given", run: func(r *rig) {
			r.turnEnded(worker)
			r.goOn()
			r.ch.take(worker)
			r.tick(worker)
		}},
		{name: "held", state: "held", run: func(r *rig) {
			r.ch.canDeliver = false
			r.d.Busy(worker)
			r.goOn()
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newSignRig(t)
			r.ch.signs["note-1"] = arrival.Sign{State: arrival.NotYet}
			c.run(r)
			if got := r.entries(worker); len(got) != 1 || got[0].State != c.state {
				t.Fatalf("entries before the start %+v, want one %s", got, c.state)
			}
			// A new start removes the note file.
			r.ch.take(worker)
			sent := len(r.ch.delivered)
			r.log.Reset()

			r.d.Forget(worker)
			r.advance(arrival.Wait)
			r.tick(worker)
			r.turnEnded(worker)

			if got := r.entries(worker); len(got) != 0 {
				t.Fatalf("entries %+v", got)
			}
			if len(r.ch.delivered) != sent {
				t.Fatalf("delivered %q", r.ch.delivered)
			}
			r.wantNothingTyped()
			if got, want := r.log.String(), "dropped 1 notes of worker-t1 at its start\n"; got != want {
				t.Fatalf("log %q, want %q", got, want)
			}
		})
	}
}

// A lost message stays unread, and a new message must not bring it along.
func TestANewMessageLeavesOutALostOne(t *testing.T) {
	cases := []struct {
		name string
		turn func(r *rig)
	}{
		{name: "session that waits", turn: func(r *rig) { r.turnEnded(worker) }},
		{name: "busy session", turn: func(r *rig) { r.d.Busy(worker) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newSignRig(t)
			r.store(worker, "lost")
			err := r.st.SaveText(store.Text{ID: firstID, To: worker, Kind: "message", State: "lost", Sends: 3, LostAt: r.now})
			if err != nil {
				t.Fatalf("SaveText: %s", err)
			}
			c.turn(r)

			r.message(worker, "new")

			if want := []string{worker + ": From lead:\nnew\n[sfy-id 000002]"}; !slices.Equal(r.ch.delivered, want) {
				t.Fatalf("delivered %q, want %q", r.ch.delivered, want)
			}
		})
	}
}
