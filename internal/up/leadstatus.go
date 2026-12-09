package up

import (
	"fmt"
	"io"

	"github.com/JacobJNilsson/simple-factory/internal/registration"
)

// leadCheck holds the checks that sfy lead status asks, so a test can fake the lead.
type leadCheck struct {
	// move moves the factory folder from the old name of the lead to the new one, so a lead that an older sfy started counts.
	move func() error
	// alive reports whether the session of name runs. For a registered lead, a gone answer clears the stale address.
	alive func(name string) (bool, error)
	// proved reports whether the latest start of the session of name proved that it runs.
	proved func(name string) bool
	// registered reports whether a session registered itself as the lead. Its hooks come from the user settings, so it has no proof marker.
	registered func() bool
}

// LeadStatus prints whether the lead runs, as "running" or "not running".
// With ready it prints "ready" when the lead runs and proved its start, and "not ready" otherwise.
// It runs in the CLI and needs no sfy process, so it works while an older sfy process runs.
func LeadStatus(env func(string) string, stdout io.Writer, ready bool) error {
	p, err := newParts(env)
	if err != nil {
		return err
	}
	check := leadCheck{
		move:       p.move,
		alive:      p.launcher.Alive,
		proved:     p.launcher.Ready,
		registered: registration.Folder{Home: p.home}.Registered,
	}
	return leadStatus(check, stdout, ready)
}

// leadStatus asks for the proof before the alive check, because a dead lead can leave its marker behind.
// A failed alive check returns its error and prints nothing.
func leadStatus(c leadCheck, stdout io.Writer, ready bool) error {
	if err := c.move(); err != nil {
		return err
	}
	proved := ready && (c.proved(leadSession) || c.registered())
	alive, err := c.alive(leadSession)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, leadAnswer(alive, ready, proved))
	return err
}

// leadAnswer returns the line that sfy lead status prints. Without ready it ignores proved.
func leadAnswer(alive, ready, proved bool) string {
	switch {
	case !ready && alive:
		return "running"
	case !ready:
		return "not running"
	case alive && proved:
		return "ready"
	}
	return "not ready"
}
