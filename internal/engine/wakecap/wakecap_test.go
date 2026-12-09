package wakecap_test

import (
	"slices"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/engine/wakecap"
)

var start = time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)

func TestDueReturnsEachMarkedSessionOnceInOrder(t *testing.T) {
	w := wakecap.New(3)
	w.Mark("worker-t2")
	w.Mark("lead")
	w.Mark("worker-t2")

	got := w.Due()
	want := []string{"lead", "worker-t2"}
	if !slices.Equal(got, want) {
		t.Fatalf("Due = %q, want %q", got, want)
	}

	got = w.Due()
	if len(got) != 0 {
		t.Fatalf("second Due = %q, want none", got)
	}
}

func TestAllowCapsTheWakesOfOneSessionInTheLastHour(t *testing.T) {
	w := wakecap.New(2)
	w.Record("worker-t1", start)
	w.Record("worker-t1", start.Add(10*time.Minute))

	// The steps run in order, because Allow remembers that it reported the cap.
	steps := []struct {
		name      string
		session   string
		after     time.Duration
		ok, first bool
		until     time.Time
	}{
		{name: "cap reached", session: "worker-t1", after: 20 * time.Minute, first: true, until: start.Add(time.Hour)},
		{name: "cap told before", session: "worker-t1", after: 30 * time.Minute, until: start.Add(time.Hour)},
		{name: "other session", session: "worker-t2", after: 30 * time.Minute, ok: true},
		{name: "oldest wake an hour old", session: "worker-t1", after: time.Hour, ok: true},
	}
	for _, s := range steps {
		ok, first, until := w.Allow(s.session, start.Add(s.after))
		if ok != s.ok || first != s.first || !until.Equal(s.until) {
			t.Fatalf("%s: Allow = %t, %t, %s, want %t, %t, %s", s.name, ok, first, until, s.ok, s.first, s.until)
		}
	}

	// A new window reports its cap again.
	w.Record("worker-t1", start.Add(time.Hour))
	ok, first, until := w.Allow("worker-t1", start.Add(time.Hour))
	want := start.Add(70 * time.Minute)
	if ok || !first || !until.Equal(want) {
		t.Fatalf("Allow in the next window = %t, %t, %s, want false, true, %s", ok, first, until, want)
	}
}
