package engine_test

import (
	"bytes"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

var leadWake = session.Spec{Name: "lead", Kind: "lead", Dir: "/work", Model: "opus", Prompt: "Start.", ResumePrompt: "sfy woke you."}

// fakeLead gives the engine the spec leadWake, or fails with err when err is set.
type fakeLead struct{ err error }

func (f fakeLead) WakeSpec() (session.Spec, error) { return leadWake, f.err }

// leadEnv is an env whose engine holds back each launcher call that it would run outside its lock.
// A test runs the held calls with startLead, so it sees the engine both before and after the lead starts.
type leadEnv struct {
	env
	held *[]func()
}

// startLead runs the launcher calls that the engine held back, in order, and forgets them.
func (v leadEnv) startLead() {
	calls := *v.held
	*v.held = nil
	for _, call := range calls {
		call()
	}
}

// goneLead returns an env whose lead session is gone, with lead waking set to on and a lead spec when spec is true.
func goneLead(t *testing.T, on, spec bool) leadEnv {
	t.Helper()
	v := leadEnv{newWakeEnv(t, config.Wake{Lead: on, MaxPerHour: 3}), new([]func())}
	v.e.SetBackground(func(call func()) { *v.held = append(*v.held, call) })
	if spec {
		v.e.SetLead(fakeLead{})
	}
	v.l.dead = map[string]bool{"lead": true}
	return v
}

func TestTheLeadWakeHandsOverTheHeldTexts(t *testing.T) {
	v := goneLead(t, true, true)
	v.l.dead = nil
	mustOK(t, v.run("lead", "", "hook permission", "Bash: ls"))
	mustOK(t, v.run("", "", "lead type", "Web: held"))
	v.l.dead = map[string]bool{"lead": true}
	mustOK(t, v.run("", "", "send", "", "lead", "hello"))

	v.tick(t)

	var got []string
	for _, m := range v.inbox(t, "lead") {
		got = append(got, m.From+": "+m.Body)
	}
	want := []string{
		"operator: hello",
		"sfy: sfy held 1 text of the operator when it started the lead again. It follows as a message from the operator.",
		"operator: Web: held",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("lead inbox %q, want %q", got, want)
	}
}

func TestAMessageWakesTheGoneLead(t *testing.T) {
	v := goneLead(t, true, true)

	mustOK(t, v.run("", "", "send", "", "lead", "hello"))
	v.tick(t)
	v.startLead()

	if !reflect.DeepEqual(v.l.started, []session.Spec{leadWake}) {
		t.Fatalf("started %+v", v.l.started)
	}
	if want := []string{"lead: sfy woke the lead, because a message arrived for it."}; !reflect.DeepEqual(v.l.notified, want) {
		t.Errorf("notified %q", v.l.notified)
	}
}

// The tick that wakes the lead also checks it, before the start in the background brings it up.
func TestTheWokenLeadIsCheckedAtTheFirstTickAfterItsStart(t *testing.T) {
	v := goneLead(t, true, true)
	mustOK(t, v.run("", "", "send", "", "lead", "hello"))
	v.tick(t)
	v.startLead()
	v.l.dead, v.l.checked = nil, nil

	v.after(t, 2*time.Second)

	if !slices.Contains(v.l.checked, "lead") {
		t.Fatalf("checked %q, want the lead", v.l.checked)
	}
}

func TestTheEngineAnswersAStatusRequestWhileTheLeadStarts(t *testing.T) {
	v := goneLead(t, true, true)

	mustOK(t, v.run("", "", "send", "", "lead", "hello"))
	v.tick(t)

	mustOK(t, v.run("", "", "status", ""))
	if len(v.l.started) != 0 {
		t.Fatalf("the tick started %+v itself", v.l.started)
	}
}

func TestASecondMessageWhileTheLeadStartsStartsNoSecondLead(t *testing.T) {
	v := goneLead(t, true, true)

	mustOK(t, v.run("", "", "send", "", "lead", "hello"))
	v.tick(t)
	mustOK(t, v.run("", "", "send", "", "lead", "again"))
	v.tick(t)
	v.startLead()

	if len(v.l.started) != 1 {
		t.Fatalf("started %+v, want one lead", v.l.started)
	}
}

func TestTheLeadDoesNotWakeWithoutItsSettingOrItsSpec(t *testing.T) {
	for name, c := range map[string]struct{ on, spec bool }{
		"setting off": {false, true},
		"no spec":     {true, false},
	} {
		t.Run(name, func(t *testing.T) {
			v := goneLead(t, c.on, c.spec)

			mustOK(t, v.run("", "", "send", "", "lead", "hello"))
			v.tick(t)
			v.startLead()

			if len(v.l.started) != 0 || len(v.l.notified) != 0 {
				t.Fatalf("started %+v, notified %q", v.l.started, v.l.notified)
			}
		})
	}
}

func TestARegisteredLeadGetsNoWake(t *testing.T) {
	v := goneLead(t, true, true)
	v.e.SetRegistration(&fakeRegistration{registered: true})

	mustOK(t, v.run("", "", "send", "", "lead", "hello"))
	v.tick(t)
	v.startLead()

	if len(v.l.started) != 0 {
		t.Fatalf("started %+v", v.l.started)
	}
}

func TestAFailedLeadWakeNotifiesAndStoresNoMessage(t *testing.T) {
	v := goneLead(t, true, true)
	v.l.startErr = errors.New("no pane")

	mustOK(t, v.run("", "", "send", "", "lead", "hello"))
	v.tick(t)
	v.startLead()

	if want := []string{"lead: sfy could not wake the lead: no pane"}; !reflect.DeepEqual(v.l.notified, want) {
		t.Errorf("notified %q", v.l.notified)
	}
	if msgs := v.inbox(t, "lead"); len(msgs) != 1 || msgs[0].Body != "hello" {
		t.Errorf("lead inbox %+v, want only the message", msgs)
	}
}

func TestAFailedWakeSpecStopsTheWakeBeforeTheReset(t *testing.T) {
	v := goneLead(t, true, true)
	v.e.SetLead(fakeLead{err: errors.New("no prompt")})

	mustOK(t, v.run("", "", "send", "", "lead", "hello"))
	v.tick(t)
	v.startLead()

	if len(v.l.stopped) != 0 || len(v.l.started) != 0 {
		t.Errorf("stopped %v, started %+v", v.l.stopped, v.l.started)
	}
	if want := []string{"lead: sfy could not wake the lead: no prompt"}; !reflect.DeepEqual(v.l.notified, want) {
		t.Errorf("notified %q", v.l.notified)
	}
}

func TestANewMessageWakesTheLeadAfterAFailedStart(t *testing.T) {
	v := goneLead(t, true, true)
	v.l.startErr = errors.New("no pane")
	mustOK(t, v.run("", "", "send", "", "lead", "hello"))
	v.tick(t)
	v.startLead()
	v.l.startErr = nil

	mustOK(t, v.run("", "", "send", "", "lead", "again"))
	v.tick(t)
	v.startLead()

	if !reflect.DeepEqual(v.l.started, []session.Spec{leadWake}) {
		t.Fatalf("started %+v", v.l.started)
	}
}

func TestAPanicInTheLeadStartIsLoggedAndTheNextMessageStartsTheLeadAgain(t *testing.T) {
	v := goneLead(t, true, true)
	var log bytes.Buffer
	v.e.SetLog(&log)
	v.l.startPanic = true
	mustOK(t, v.run("", "", "send", "", "lead", "hello"))
	v.tick(t)

	v.startLead()

	if !strings.Contains(log.String(), "panic: no pane library") {
		t.Errorf("log %q does not name the panic", log.String())
	}
	mustOK(t, v.run("", "", "send", "", "lead", "again"))
	v.tick(t)
	v.startLead()
	if !reflect.DeepEqual(v.l.started, []session.Spec{leadWake}) {
		t.Fatalf("started %+v", v.l.started)
	}
}

func TestAFailedNotifyAfterALeadWakeOnlyWritesTheLog(t *testing.T) {
	v := goneLead(t, true, true)
	v.l.notifyErr = errors.New("no notify")
	var log bytes.Buffer
	v.e.SetLog(&log)

	mustOK(t, v.run("", "", "send", "", "lead", "hello"))
	v.tick(t)
	v.startLead()

	if got := strings.Count(log.String(), "notify of lead failed: no notify"); got != 1 {
		t.Errorf("log %q", log.String())
	}
}

func TestTheCapOfTheLeadOnlyWritesTheLog(t *testing.T) {
	v := goneLead(t, true, true)
	var log bytes.Buffer
	v.e.SetLog(&log)

	for range 4 {
		mustOK(t, v.run("", "", "send", "", "lead", "hello"))
		v.tick(t)
		v.startLead()
	}

	if len(v.l.started) != 3 {
		t.Fatalf("%d wakes, want 3", len(v.l.started))
	}
	if got := v.leadNotes(t, "times in the last hour"); len(got) != 0 {
		t.Errorf("the lead got %q", got)
	}
	if !strings.Contains(log.String(), "woke lead 3 times in the last hour") {
		t.Errorf("log %q", log.String())
	}
}
