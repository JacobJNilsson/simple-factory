package engine_test

// These tests check sfy lead type, which types the operator's plain text into the lead at once.
// sfy holds the text while a dialog is open or a lead that it started has sent no hook. Neither the answer nor sfy.log holds the text.

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLeadTypeTypesTwoTextsInARowIntoALeadThatWaits(t *testing.T) {
	v := newEnv(t)
	mustOK(t, v.run("lead", "", "hook idle", ""))

	mustOK(t, v.run("", "", "lead type", "Web: one"))
	mustOK(t, v.run("", "", "lead type", "Web: two"))

	got := unmarked(v.l.sent)
	if want := []string{"lead: Web: one", "lead: Web: two"}; !slices.Equal(got, want) {
		t.Fatalf("typed %q, want %q", v.l.sent, want)
	}
}

func TestLeadTypeNamesWhyItHoldsTheTextForAStartingLead(t *testing.T) {
	const held = "The lead does not wait for input now. sfy types the text when it waits. Reason: the lead is starting."
	text := []string{"lead: Web: early"}
	tests := []struct {
		name  string
		start func(t *testing.T) env
		// atOnce is what sfy types before the lead's first hook report.
		atOnce []string
		answer string
	}{
		{"sfy up started the lead", func(t *testing.T) env {
			v := newEnv(t)
			v.l.unproven = map[string]bool{"lead": true}
			mustOK(t, v.run("", "", "starting", ""))
			return v
		}, nil, held},
		{"sfy woke the lead", func(t *testing.T) env {
			v := goneLead(t, true, true)
			mustOK(t, v.run("", "", "send", "", "lead", "hello"))
			v.tick(t)
			v.l.dead, v.l.unproven = nil, map[string]bool{"lead": true}
			v.startLead()
			return v.env
		}, nil, held},
		{"the lead is ready before its first hook", func(t *testing.T) env {
			v := newEnv(t)
			mustOK(t, v.run("", "", "starting", ""))
			return v
		}, nil, held},
		{"the lead registers after a start", func(t *testing.T) env {
			v := newEnv(t)
			mustOK(t, v.run("", "", "starting", ""))
			v.e.SetRegistration(&fakeRegistration{registered: true})
			return v
		}, text, "Typed the text."},
		{"the lead was ready 30 seconds ago and sent no hook", func(t *testing.T) env {
			v := newEnv(t)
			mustOK(t, v.run("", "", "starting", ""))
			v.tick(t)
			v.clock.now = v.clock.now.Add(30 * time.Second)
			return v
		}, text, "Typed the text."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := tc.start(t)
			before := len(v.l.sent)

			a := v.run("", "", "lead type", "Web: early")

			mustOK(t, a)
			got := unmarked(v.l.sent[before:])
			if !slices.Equal(got, tc.atOnce) || a.Text != tc.answer {
				t.Fatalf("typed %q, text %q", got, a.Text)
			}
			mustOK(t, v.run("lead", "", "hook busy", ""))
			got = unmarked(v.l.sent[before:])
			if !slices.Equal(got, text) {
				t.Fatalf("typed %q after the hook", got)
			}
		})
	}
}

func TestLeadTypeTypesAHeldTextOnce30SecondsAfterAReadyLeadSendsNoHook(t *testing.T) {
	v := newEnv(t)
	v.l.unproven = map[string]bool{"lead": true}
	mustOK(t, v.run("", "", "starting", ""))
	mustOK(t, v.run("", "", "lead type", "Web: early"))
	v.clock.now = v.clock.now.Add(time.Minute)
	v.l.unproven = nil
	v.tick(t)
	v.clock.now = v.clock.now.Add(29 * time.Second)

	v.tick(t)

	if len(v.l.sent) != 0 {
		t.Fatalf("typed %q before the hold ended", v.l.sent)
	}
	v.clock.now = v.clock.now.Add(time.Second)
	v.tick(t)
	v.tick(t)
	got := unmarked(v.l.sent)
	if want := []string{"lead: Web: early"}; !slices.Equal(got, want) {
		t.Fatalf("typed %q, want %q", got, want)
	}
}

func TestLeadTypeKeepsATextThatAStartingLeadHoldsWhenADialogOpens(t *testing.T) {
	v := newEnv(t)
	mustOK(t, v.run("", "", "starting", ""))
	mustOK(t, v.run("", "", "lead type", "Web: early"))
	mustOK(t, v.run("lead", "", "hook permission", "Bash: ls"))
	v.clock.now = v.clock.now.Add(time.Minute)

	v.tick(t)

	if len(v.l.sent) != 0 {
		t.Fatalf("typed %q while the dialog is open", v.l.sent)
	}
	mustOK(t, v.run("lead", "", "hook tool-done", ""))
	got := unmarked(v.l.sent)
	if want := []string{"lead: Web: early"}; !slices.Equal(got, want) {
		t.Fatalf("typed %q, want %q", got, want)
	}
}

func TestLeadTypeTypesTheTextIntoALeadThatWaits(t *testing.T) {
	tests := []struct {
		name string
		text string
	}{
		{"one line", "Web: hi there"},
		{"three lines keep their line breaks", "Web: first\nsecond\n\tthird"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := newEnv(t)
			mustOK(t, v.run("lead", "", "hook idle", ""))

			a := v.run("", "", "lead type", tc.text)

			mustOK(t, a)
			got := unmarked(v.l.sent)
			if want := []string{"lead: " + tc.text}; !slices.Equal(got, want) || a.Text != "Typed the text." {
				t.Fatalf("typed %q, text %q", v.l.sent, a.Text)
			}
		})
	}
}

func TestLeadTypeHoldsTheTextWhileThePermissionPromptIsOpen(t *testing.T) {
	v := newEnv(t)
	mustOK(t, v.run("lead", "", "hook busy", ""))
	mustOK(t, v.run("lead", "", "hook permission", "Bash: ls"))

	a := v.run("", "", "lead type", "Web: later")

	mustOK(t, a)
	const want = "The lead does not wait for input now. sfy types the text when it waits. Reason: a permission prompt or a question is open."
	if len(v.l.sent) != 0 || a.Text != want {
		t.Fatalf("typed %q, text %q", v.l.sent, a.Text)
	}
	mustOK(t, v.run("lead", "", "hook turn-ended", ""))
	got := unmarked(v.l.sent)
	if want := []string{"lead: Web: later"}; !slices.Equal(got, want) {
		t.Fatalf("typed %q, want %q", v.l.sent, want)
	}
}

func TestLeadTypeTypesIntoARunningTurn(t *testing.T) {
	v := newEnv(t)
	mustOK(t, v.run("lead", "", "hook busy", ""))

	a := v.run("", "", "lead type", "Web: now")

	mustOK(t, a)
	if want := "Typed the text into the running turn. The lead reads it after its current tool call or at the end of the turn."; a.Text != want {
		t.Fatalf("text %q, want %q", a.Text, want)
	}
	mustOK(t, v.run("lead", "", "hook permission", "Bash: ls"))
	mustOK(t, v.run("", "", "lead type", "Web: held"))
	mustOK(t, v.run("lead", "", "hook working", ""))
	got := unmarked(v.l.sent)
	if want := []string{"lead: Web: now"}; !slices.Equal(got, want) {
		t.Fatalf("typed %q while the dialog is open, want %q", v.l.sent, want)
	}
	mustOK(t, v.run("lead", "", "hook tool-done", ""))
	got = unmarked(v.l.sent)
	if want := []string{"lead: Web: now", "lead: Web: held"}; !slices.Equal(got, want) {
		t.Fatalf("typed %q, want %q", v.l.sent, want)
	}
}

func TestLeadTypeRefusesTextThatIsNotPlainInput(t *testing.T) {
	tests := []struct {
		name    string
		text    string
		mention string
	}{
		{"blank", " \n\t ", "needs text"},
		{"slash command", "/model opus", "starts with /"},
		{"slash command after spaces", "  /model opus", "starts with /"},
		{"escape sequence", "Web: \x1b[A", "control characters"},
		{"carriage return", "Web: a\rb", "control characters"},
		{"over 16 KiB", strings.Repeat("a", 16<<10+1), "at most 16384 bytes"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := newEnv(t)
			mustOK(t, v.run("lead", "", "hook idle", ""))

			a := v.run("", "", "lead type", tc.text)

			mustFail(t, a, tc.mention)
			if len(v.l.sent) != 0 {
				t.Errorf("typed %q", v.l.sent)
			}
		})
	}
}

func TestLeadTypeTakesExactly16KiB(t *testing.T) {
	v := newEnv(t)
	mustOK(t, v.run("lead", "", "hook idle", ""))

	mustOK(t, v.run("", "", "lead type", strings.Repeat("a", 16<<10)))
}

func TestLeadTypeWithoutALeadFails(t *testing.T) {
	v := newEnv(t)
	v.l.dead = map[string]bool{"lead": true}

	mustFail(t, v.run("", "", "lead type", "Web: hi"), "no lead runs")
	if len(v.l.sent) != 0 {
		t.Fatalf("typed %q", v.l.sent)
	}
}

// unmarked returns the sent lines without their mark lines, for a test that is not about marks.
func unmarked(sent []string) []string {
	out := slices.Clone(sent)
	for i := range out {
		out[i], _, _ = strings.Cut(out[i], "\n[sfy-id ")
	}
	return out
}

func TestLeadCommandCancelDropsAHeldCommandAndKeepsAHeldText(t *testing.T) {
	v := newEnv(t)
	mustOK(t, v.run("lead", "", "hook permission", "Bash: ls"))
	mustOK(t, v.run("", "", "lead type", "Web: kept"))
	mustOK(t, v.run("", "", "lead command", "", "/model", "opus"))

	a := v.run("", "", "lead command", "", "--cancel")
	mustOK(t, v.run("lead", "", "hook idle", ""))

	mustOK(t, a)
	got := unmarked(v.l.sent)
	if want := []string{"lead: Web: kept"}; !slices.Equal(got, want) || a.Text != "Dropped 1 held commands." {
		t.Fatalf("typed %q, text %q", v.l.sent, a.Text)
	}
}

func TestLeadTypeLeavesNoPartOfTheTextInTheLog(t *testing.T) {
	v := newEnv(t)
	var log strings.Builder
	v.e.SetLog(&log)
	mustOK(t, v.run("lead", "", "hook idle", ""))
	mustOK(t, v.run("", "", "lead type", "Web: secret-typed"))
	mustOK(t, v.run("lead", "", "hook permission", "Bash: ls"))
	mustOK(t, v.run("", "", "lead type", "Web: secret-held"))
	mustOK(t, v.run("lead", "", "hook turn-ended", ""))
	mustOK(t, v.run("lead", "", "hook permission", "Bash: ls"))
	mustOK(t, v.run("", "", "lead type", "Web: secret-handed"))
	if err := v.e.HandOverTexts(); err != nil {
		t.Fatal(err)
	}
	mustOK(t, v.run("lead", "", "hook busy", ""))
	mustOK(t, v.run("", "", "lead type", "Web: secret-midturn"))

	if got := log.String(); strings.Contains(got, "secret") || !strings.Contains(got, "text typed to lead during its turn") || !strings.Contains(got, "text typed to lead\n") || !strings.Contains(got, "text held for lead") || !strings.Contains(got, "handed 1 held text to lead") {
		t.Fatalf("log: %q", got)
	}
	got := unmarked(v.l.sent)
	if want := []string{"lead: Web: secret-typed", "lead: Web: secret-held", "lead: Web: secret-midturn"}; !slices.Equal(got, want) {
		t.Fatalf("typed %q, want %q", v.l.sent, want)
	}
}

func TestHandOverTextsSendsTheHeldTextsAsMessagesAndDropsTheCommands(t *testing.T) {
	const statement = "sfy held 2 texts of the operator when it stopped or restarted. They follow as messages from the operator."
	tests := []struct {
		name string
		// canDeliver makes the channel take each message at once.
		canDeliver bool
	}{
		{"a channel that delivers", true},
		{"a channel that cannot deliver", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := newEnv(t)
			v.ch.canDeliver = tc.canDeliver
			mustOK(t, v.run("lead", "", "hook permission", "Bash: ls"))
			mustOK(t, v.run("", "", "lead type", "Web: first"))
			mustOK(t, v.run("", "", "lead command", "", "/model", "opus"))
			mustOK(t, v.run("", "", "lead type", "Web: second"))

			err := v.e.HandOverTexts()

			if err != nil {
				t.Fatal(err)
			}
			if tc.canDeliver {
				// The two held texts took the first two ids.
				if want := []string{"lead: From sfy:\n" + statement + "\n[sfy-id 1794744000000000000-000003]",
					"lead: From operator:\nWeb: first\nEnd of the message from operator.\n[sfy-id 1794744000000000000-000004]",
					"lead: From operator:\nWeb: second\nEnd of the message from operator.\n[sfy-id 1794744000000000000-000005]"}; !slices.Equal(v.ch.delivered, want) {
					t.Fatalf("delivered %q, want %q", v.ch.delivered, want)
				}
				return
			}
			var got []string
			for _, m := range v.inbox(t, "lead") {
				got = append(got, m.From+": "+m.Body)
			}
			if want := []string{"sfy: " + statement, "operator: Web: first", "operator: Web: second"}; !slices.Equal(got, want) {
				t.Fatalf("lead inbox %q, want %q", got, want)
			}
		})
	}
}

func TestHandOverTextsSaysOneTextInTheSingularAndSendsNothingWhenNoneWaits(t *testing.T) {
	v := newEnv(t)

	err := v.e.HandOverTexts()

	if err != nil || len(v.inbox(t, "lead")) != 0 {
		t.Fatalf("error %v, inbox %+v", err, v.inbox(t, "lead"))
	}
	mustOK(t, v.run("lead", "", "hook permission", "Bash: ls"))
	mustOK(t, v.run("", "", "lead type", "Web: only"))
	if err := v.e.HandOverTexts(); err != nil {
		t.Fatal(err)
	}
	msgs := v.inbox(t, "lead")
	if len(msgs) != 2 || msgs[0].Body != "sfy held 1 text of the operator when it stopped or restarted. It follows as a message from the operator." {
		t.Fatalf("lead inbox %+v", msgs)
	}
}

func TestOnlyTheOperatorMayRunLeadType(t *testing.T) {
	v := newEnv(t)
	mustOK(t, v.run("lead", "", "hook idle", ""))

	mustFail(t, v.run("lead", "", "lead type", "Web: hi"), "not for a lead")
	mustFail(t, v.run("worker-t1", "t1", "lead type", "Web: hi"), "not for a worker")
	if len(v.l.sent) != 0 {
		t.Fatalf("typed %q", v.l.sent)
	}
}
