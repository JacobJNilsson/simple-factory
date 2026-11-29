package launcher

// A lead start counts only when the lead's session runs its start hook while the session is alive.
// A failed resume gets one fresh start. A failed fresh start, or a failed stop, gets no further start.

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/agentprefix"
	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/mux"
	"github.com/JacobJNilsson/simple-factory/internal/provider"
)

// check is one answer of Alive for the lead.
type check struct {
	alive bool
	err   error
}

var (
	live   = check{alive: true}
	gone   = check{}
	broken = check{err: errors.New("no server")}
)

// never is the hookAt of a start whose hook never runs.
const never = -1

// leadRun scripts one start of the lead. In alive and panes, the last answer repeats.
type leadRun struct {
	// alive lists the answers of Alive in order.
	alive []check
	// hookAt is the index of the first Alive call after the start hook ran.
	hookAt int
	// panes lists the answers of Capture in order. Without panes, Capture returns no text.
	panes []string
}

// provedRun is a start whose session lives and runs its hook at once.
var provedRun = leadRun{alive: []check{live}, hookAt: 0}

// leadScript feeds the fake mux and the fake provider the same starts of the lead.
type leadScript struct {
	runs []leadRun
	// started counts the starts. checks and captures count the Alive and Capture calls of the current start.
	started  int
	checks   int
	captures int
	// stopped is set by a Stop that works.
	stopped bool
}

func (s *leadScript) start() {
	s.started, s.checks, s.captures, s.stopped = s.started+1, 0, 0, false
}

func (s *leadScript) pane() string {
	if s.started == 0 {
		return ""
	}
	panes := s.runs[s.started-1].panes
	if len(panes) == 0 {
		return ""
	}
	text := panes[min(s.captures, len(panes)-1)]
	s.captures++
	return text
}

func (s *leadScript) alive() (bool, error) {
	if s.started == 0 || s.stopped {
		return false, nil
	}
	answers := s.runs[s.started-1].alive
	c := answers[min(s.checks, len(answers)-1)]
	s.checks++
	return c.alive, c.err
}

func (s *leadScript) ready() bool {
	if s.started == 0 {
		return false
	}
	at := s.runs[s.started-1].hookAt
	return at != never && s.checks >= at
}

// leadRig returns a fake mux and a fake provider that play the runs in order. A poll takes no time.
func leadRig(t *testing.T, runs ...leadRun) (*fakeMux, *fakeProvider) {
	t.Helper()
	pause := leadPoll
	leadPoll = 0
	t.Cleanup(func() { leadPoll = pause })
	s := &leadScript{runs: runs}
	return &fakeMux{lead: s}, &fakeProvider{lead: s}
}

func withWait(m *fakeMux, p *fakeProvider, wait time.Duration, log io.Writer) Launcher {
	return WithAdapters(m, map[string]provider.Provider{"claude": p}, "claude", wait, agentprefix.Prefix{}, log)
}

var leadSpec = engine.SessionSpec{Name: "lead", Kind: "lead"}

func TestAFreshLeadThatExitsAtOnceFailsAndIsStopped(t *testing.T) {
	m, p := leadRig(t, leadRun{alive: []check{gone}, hookAt: never})

	resumed, err := withWait(m, p, time.Hour, nil).StartLead(leadSpec)

	var failed *LeadStartError
	if !errors.As(err, &failed) || failed.Why != "its session ended before its SessionStart hook ran" || resumed {
		t.Fatalf("resumed %v, err %v", resumed, err)
	}
	if !reflect.DeepEqual(m.starts, []string{"lead"}) || !reflect.DeepEqual(m.stops, []string{"lead", "lead"}) {
		t.Errorf("starts %v, stops %v, want one start with a stop before and after it", m.starts, m.stops)
	}
}

func TestAFreshLeadStartsOnlyWithProofFromALiveSession(t *testing.T) {
	for _, c := range []struct {
		name    string
		run     leadRun
		wait    time.Duration
		wantWhy string
	}{
		{"proof after several polls", leadRun{alive: []check{live}, hookAt: 3}, time.Hour, ""},
		{"no proof within the timeout", leadRun{alive: []check{live}, hookAt: never}, time.Millisecond,
			"its SessionStart hook did not run within 1ms"},
		{"a timeout after a failed check", leadRun{alive: []check{broken}, hookAt: never}, time.Millisecond,
			"its SessionStart hook did not run within 1ms: no server"},
		{"a failed check between two gone answers", leadRun{alive: []check{gone, broken, gone, live}, hookAt: 4}, time.Hour, ""},
		{"one gone answer before a live one", leadRun{alive: []check{gone, live}, hookAt: 2}, time.Hour, ""},
		{"proof from a dead session", leadRun{alive: []check{gone}, hookAt: 0}, time.Hour,
			"its session ended before its SessionStart hook ran"},
	} {
		m, p := leadRig(t, c.run)

		_, err := withWait(m, p, c.wait, nil).StartLead(leadSpec)

		why := ""
		var failed *LeadStartError
		if errors.As(err, &failed) {
			why = failed.Why
		} else if err != nil {
			t.Errorf("%s: err %v", c.name, err)
		}
		if why != c.wantWhy || len(m.starts) != 1 {
			t.Errorf("%s: why %q, starts %v, want why %q and one start", c.name, why, m.starts, c.wantWhy)
		}
	}
}

func TestAResumeThatEndsLaterFallsBackToAProvedFreshStart(t *testing.T) {
	m, p := leadRig(t,
		leadRun{alive: []check{live, live, live, live, gone}, hookAt: never},
		provedRun,
	)
	p.resumable = true
	var log bytes.Buffer

	resumed, err := withWait(m, p, time.Hour, &log).StartLead(leadSpec)

	if err != nil || resumed {
		t.Fatalf("resumed %v, err %v", resumed, err)
	}
	if len(p.specs) != 2 || p.specs[0].Fresh || !p.specs[1].Fresh {
		t.Errorf("specs %+v, want a resume and a fresh start", p.specs)
	}
	if !strings.Contains(log.String(), "its session ended before its SessionStart hook ran") {
		t.Errorf("log %q lacks the reason of the failed resume", log.String())
	}
}

func TestAResumeGetsAtMostOneFreshStart(t *testing.T) {
	ended := leadRun{alive: []check{gone}, hookAt: never}
	for _, c := range []struct {
		name        string
		runs        []leadRun
		stopErr     error
		wantResumed bool
		wantStarts  int
		wantFailed  bool
	}{
		{"a proved resume", []leadRun{provedRun}, nil, true, 1, false},
		{"a failed resume and a failed fresh start", []leadRun{ended, ended}, nil, false, 2, true},
		{"a failed resume whose stop fails", []leadRun{{alive: []check{live}, hookAt: never}}, errors.New("kill failed"), false, 1, true},
	} {
		m, p := leadRig(t, c.runs...)
		p.resumable, m.stopErr = true, c.stopErr

		resumed, err := withWait(m, p, time.Millisecond, nil).StartLead(leadSpec)

		var failed *LeadStartError
		if resumed != c.wantResumed || len(m.starts) != c.wantStarts || errors.As(err, &failed) != c.wantFailed ||
			(c.stopErr != nil && !errors.Is(err, c.stopErr)) {
			t.Errorf("%s: resumed %v, starts %v, err %v", c.name, resumed, m.starts, err)
		}
	}
}

func TestAFailedLeadStartKeepsTheLastTextOfItsTerminal(t *testing.T) {
	var many []string
	for i := 1; i <= 25; i++ {
		many = append(many, fmt.Sprintf("line %d", i), "")
	}
	for _, c := range []struct {
		name       string
		panes      []string
		captureErr error
		wantPane   string
		wantNote   string
	}{
		// Three captures run: one right after the start, one at the second check, and one before the stop.
		{"the last text survives the exit", []string{"", "starting", "Log in first\n\n", "  \n"}, nil, "Log in first", ""},
		{"a set without a capture template", nil, mux.ErrNoCapture, "", "the template set has no capture template"},
		{"failed captures", nil, errors.New("no pane"), "", "sfy could not read the lead's terminal before it closed"},
		{"only blank captures", []string{" \n\n"}, nil, "", "sfy could not read the lead's terminal before it closed"},
		{"the last 20 lines that are not blank", []string{strings.Join(many, "\n")}, nil,
			"line 6\nline 7\nline 8\nline 9\nline 10\nline 11\nline 12\nline 13\nline 14\nline 15\n" +
				"line 16\nline 17\nline 18\nline 19\nline 20\nline 21\nline 22\nline 23\nline 24\nline 25", ""},
		{"no escape sequences or control characters", []string{"\x1b[31mred\x1b[0m\tok\a\r\n\x1b]0;title\a\x00done"}, nil, "red ok\ndone", ""},
		// 1000 euro signs take 3000 bytes. The last 2048 bytes hold 682 whole signs and 2 bytes of a cut one.
		{"at most 2 KiB of whole characters", []string{strings.Repeat("€", 1000)}, nil, strings.Repeat("€", 682), ""},
	} {
		m, p := leadRig(t, leadRun{alive: []check{gone}, hookAt: never, panes: c.panes})
		m.captureErr = c.captureErr

		_, err := withWait(m, p, time.Hour, nil).StartLead(leadSpec)

		var failed *LeadStartError
		if !errors.As(err, &failed) {
			t.Fatalf("%s: err %v", c.name, err)
		}
		if failed.Pane != c.wantPane || failed.PaneNote != c.wantNote {
			t.Errorf("%s: pane %q, note %q, want pane %q, note %q", c.name, failed.Pane, failed.PaneNote, c.wantPane, c.wantNote)
		}
	}
}

func TestAFailedResumeAndFreshStartReportThePaneOfTheFreshStart(t *testing.T) {
	m, p := leadRig(t,
		leadRun{alive: []check{gone}, hookAt: never, panes: []string{"resume text"}},
		leadRun{alive: []check{gone}, hookAt: never, panes: []string{"fresh text"}},
	)
	p.resumable = true

	_, err := withWait(m, p, time.Hour, nil).StartLead(leadSpec)

	var failed *LeadStartError
	if !errors.As(err, &failed) || failed.Pane != "fresh text" {
		t.Fatalf("err %v, failed %+v", err, failed)
	}
}

func TestALeadStartErrorLeavesThePaneOutOfItsText(t *testing.T) {
	err := &LeadStartError{Why: "its session ended before its SessionStart hook ran", Pane: "private chat text"}

	if got := err.Error(); got != "the lead did not start: its session ended before its SessionStart hook ran" {
		t.Errorf("Error() = %q", got)
	}
}

func TestALeadStartOfTheEngineWaitsForTheSameProof(t *testing.T) {
	m, p := leadRig(t, leadRun{alive: []check{gone}, hookAt: never}, provedRun)
	p.resumable = true

	err := withWait(m, p, time.Hour, nil).Start(leadSpec)

	if err != nil || len(p.specs) != 2 || !p.specs[1].Fresh {
		t.Fatalf("err %v, specs %+v", err, p.specs)
	}
}
