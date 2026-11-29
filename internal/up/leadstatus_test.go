package up

import (
	"bytes"
	"errors"
	"testing"
)

// sfy lead status prints whether the lead runs, and with --ready whether it also proved its latest start.
// A failed alive check is an error, so the caller never reads a guess as an answer.

var errAliveCheck = errors.New("the alive template failed")

// noMove stands for a factory folder that holds no lead under its old name.
func noMove() error { return nil }

func TestLeadStatus(t *testing.T) {
	cases := []struct {
		name       string
		ready      bool
		alive      bool
		marker     bool
		registered bool
		want       string
	}{
		{name: "a live lead runs", alive: true, want: "running\n"},
		{name: "a gone lead does not run", alive: false, marker: true, want: "not running\n"},
		{name: "a live lead without a marker is not ready", ready: true, alive: true, want: "not ready\n"},
		{name: "a dead lead with an old marker is not ready", ready: true, alive: false, marker: true, want: "not ready\n"},
		{name: "a live lead with the marker is ready", ready: true, alive: true, marker: true, want: "ready\n"},
		{name: "a live registered lead without a marker is ready", ready: true, alive: true, registered: true, want: "ready\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			check := leadCheck{
				move:       noMove,
				alive:      func(string) (bool, error) { return tc.alive, nil },
				proved:     func(string) bool { return tc.marker },
				registered: func() bool { return tc.registered },
			}

			err := leadStatus(check, &out, tc.ready)
			if err != nil {
				t.Fatal(err)
			}

			if out.String() != tc.want {
				t.Errorf("printed %q, want %q", out.String(), tc.want)
			}
		})
	}
}

func TestLeadStatusReturnsAFailedAliveCheck(t *testing.T) {
	for _, ready := range []bool{false, true} {
		var out bytes.Buffer
		check := leadCheck{
			move:       noMove,
			alive:      func(string) (bool, error) { return false, errAliveCheck },
			proved:     func(string) bool { return true },
			registered: func() bool { return false },
		}

		err := leadStatus(check, &out, ready)

		if !errors.Is(err, errAliveCheck) || out.Len() > 0 {
			t.Errorf("ready %v: error %v, printed %q, want the alive error and no output", ready, err, out.String())
		}
	}
}
