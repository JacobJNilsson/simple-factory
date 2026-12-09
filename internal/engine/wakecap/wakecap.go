// Package wakecap holds which sessions are due for a wake and how often each woke in the last hour.
// It keeps both in memory only, so a restart of sfy empties them.
package wakecap

import (
	"maps"
	"slices"
	"time"
)

// window is the span in which the cap counts the wakes of one session.
const window = time.Hour

// Wakes holds the due sessions and the recent wakes of one factory. It is not safe for concurrent use.
type Wakes struct {
	maxPerHour int
	due        map[string]bool
	times      map[string][]time.Time
	// capped holds the sessions for which Allow already returned first.
	capped map[string]bool
}

// New returns a Wakes that allows maxPerHour wakes of each session in one hour. maxPerHour must be at least 1.
func New(maxPerHour int) *Wakes {
	return &Wakes{maxPerHour: maxPerHour, due: map[string]bool{}, times: map[string][]time.Time{}, capped: map[string]bool{}}
}

// Mark makes the named session due for a wake.
func (w *Wakes) Mark(name string) { w.due[name] = true }

// Due returns the due sessions, sorted, and leaves none due.
func (w *Wakes) Due() []string {
	names := slices.Sorted(maps.Keys(w.due))
	clear(w.due)
	return names
}

// Allow reports whether the named session woke fewer than the cap's number of times in the hour before now.
// When the cap stops the wake, until is when it allows one again.
// first is true only for the first such answer since Allow last allowed the session.
func (w *Wakes) Allow(name string, now time.Time) (ok, first bool, until time.Time) {
	times := slices.DeleteFunc(w.times[name], func(at time.Time) bool { return now.Sub(at) >= window })
	w.times[name] = times
	if len(times) < w.maxPerHour {
		delete(w.capped, name)
		return true, false, time.Time{}
	}
	first = !w.capped[name]
	w.capped[name] = true
	return false, first, times[0].Add(window)
}

// Record counts one wake of the named session at now toward the cap.
func (w *Wakes) Record(name string, now time.Time) {
	w.times[name] = append(w.times[name], now)
}
