package engine_test

// These tests check that sfy types nothing into a session that it started until the session proves that start.
// Typed text ends with Enter, which could pick an answer in a startup screen such as a trust question.

import (
	"slices"
	"strings"
	"testing"
	"time"
)

const newMessage = "New message. Run: sfy inbox"

func TestNothingIsTypedIntoALeadBeforeItProvesItsStart(t *testing.T) {
	v := newEnv(t)
	v.l.unproven = map[string]bool{"lead": true}
	mustOK(t, v.run("", "", "send", "", "lead", "waits since before the start"))
	mustOK(t, v.run("", "", "starting", ""))

	a := v.run("", "", "lead type", "Web: early")
	v.clock.now = v.clock.now.Add(6 * time.Minute)
	v.tick(t)

	mustOK(t, a)
	const held = "The lead does not wait for input now. sfy types the text when it waits. Reason: the lead is starting."
	if a.Text != held || len(v.l.sent) != 0 {
		t.Fatalf("typed %q, text %q", v.l.sent, a.Text)
	}

	// A restart of sfy hands the held text over as a message, and neither process types it or a note.
	if err := v.e.HandOverTexts(); err != nil {
		t.Fatal(err)
	}
	v.restart(v.st)
	v.clock.now = v.clock.now.Add(6 * time.Minute)
	v.tick(t)
	// The start fails, and the next one gets the messages.
	v.l.dead = map[string]bool{"lead": true}
	v.tick(t)
	v.l.dead = nil
	mustOK(t, v.run("", "", "starting", ""))
	v.tick(t)
	if len(v.l.sent) != 0 {
		t.Fatalf("typed %q before the start", v.l.sent)
	}

	// The start takes a while, and then sfy proves it.
	v.clock.now = v.clock.now.Add(time.Minute)
	v.l.unproven = nil
	v.tick(t)
	v.tick(t)

	if want := []string{"lead: " + newMessage}; !slices.Equal(v.l.sent, want) {
		t.Fatalf("typed %q, want %q", v.l.sent, want)
	}
	inbox := v.run("lead", "", "inbox", "")
	mustOK(t, inbox)
	if !strings.Contains(inbox.Text, "waits since before the start") || !strings.Contains(inbox.Text, "Web: early") {
		t.Fatalf("inbox %q", inbox.Text)
	}
}

func TestNothingIsTypedIntoAWorkerBeforeItProvesItsStart(t *testing.T) {
	v := newEnv(t)
	v.l.unproven = map[string]bool{"worker-t1": true}
	v.queue(t, 1)
	v.tick(t)
	mustOK(t, v.run("lead", "", "send", "", "worker-t1", "hello"))
	v.clock.now = v.clock.now.Add(6 * time.Minute)
	v.tick(t)
	if len(v.l.sent) != 0 {
		t.Fatalf("typed %q before the start", v.l.sent)
	}

	v.l.unproven = nil
	v.tick(t)

	if want := []string{"worker-t1: " + newMessage}; !slices.Equal(v.l.sent, want) {
		t.Fatalf("typed %q, want %q", v.l.sent, want)
	}
}

// A session that an older sfy started has no record of its start and may have no proof.
func TestASessionWithNoRecordedStartGetsItsNotes(t *testing.T) {
	v := newEnv(t)
	v.l.unproven = map[string]bool{"lead": true}
	mustOK(t, v.run("", "", "send", "", "lead", "hello"))
	v.clock.now = v.clock.now.Add(6 * time.Minute)

	v.tick(t)

	if want := []string{"lead: " + newMessage}; !slices.Equal(v.l.sent, want) {
		t.Fatalf("typed %q, want %q", v.l.sent, want)
	}
}
