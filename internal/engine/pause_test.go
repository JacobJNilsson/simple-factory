package engine_test

import (
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/pause"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

func TestAQueuedTaskStartsOnlyAfterThePauseEnds(t *testing.T) {
	v := newEnv(t)
	hook := &fakeStartHook{answer: func(engine.StartQuestion, time.Time) (bool, error) { return true, nil }}
	v.e.SetStartHook(hook)
	v.e.SetPause(func() (pause.Pause, bool) { return pause.ReadOwn(v.home) })
	v.create(t, 1, 1, task.Queued)
	if _, err := pause.Write(v.home, pause.Pause{Since: v.clock.now, By: pause.Lead, Factory: "web"}); err != nil {
		t.Fatal(err)
	}

	v.tick(t)

	if unread, err := v.st.Unread("lead"); err != nil || len(unread) != 1 || !strings.Contains(unread[0].Body, "paused by the lead of factory web.") {
		t.Fatalf("the lead got %+v, %v", unread, err)
	}
	if got := v.state(t, "t1").State; got != task.Queued || len(hook.asked) != 0 {
		t.Fatalf("t1 is %s after %d hook calls, want queued and no call", got, len(hook.asked))
	}
	out := v.run("", "", "status", "").Text
	first, _, _ := strings.Cut(out, "\n")
	want := "Paused since " + v.clock.now.Local().Format("2006-01-02 15:04") + " by the lead of factory web. Run: sfy resume."
	if first != want || !strings.Contains(out, "queued (paused)") {
		t.Fatalf("status = %q, want the first line %q and a paused label", out, want)
	}

	if err := pause.Remove(v.home); err != nil {
		t.Fatal(err)
	}
	v.tick(t)

	if got := v.state(t, "t1").State; got != task.Working {
		t.Fatalf("t1 is %s after the resume, want working", got)
	}
}
