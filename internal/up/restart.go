package up

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/lead"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/server"
)

// ErrNotAllowed reports that a worker or reviewer ran sfy restart.
var ErrNotAllowed = errors.New("only the operator and the lead run sfy restart")

// ErrNotStopped reports a sfy process that kept answering after its session ended.
var ErrNotStopped = errors.New("the sfy process still answers after it was stopped. Stop it by hand and run sfy")

// leadSession is the multiplexer session of the lead.
const leadSession = protocol.Lead

// mayRestart reports whether the agent may run sfy restart. The operator has no agent name.
func mayRestart(agent string) bool { return agent == "" || protocol.AgentName(agent) == leadSession }

// restart stops the sfy process and starts it again as a plain sfy does.
// The multiplexer ends the sfy session with a hangup, which the sfy process handles by removing its socket and lock file.
// A running lead keeps its session and chat, and gets a note. Workers and reviewers keep their sessions, and their tasks stay on disk.
// Before it stops anything, it prints what changed in the definition since the last start, and the note repeats those lines.
// With o.headless set, the new process runs detached and restart starts no lead.
func restart(o options) error {
	// The report only informs, so a broken state file must not keep the factory from a restart.
	changes, err := definitionReport(o.home, o.config, o.proc, o.layers)
	if err != nil {
		_, _ = fmt.Fprintln(o.warn, "sfy: warning: no definition report: "+err.Error())
	}
	for _, line := range changes {
		if _, err := fmt.Fprintln(o.out, line); err != nil {
			return err
		}
	}
	var stopped []string
	serveAlive, err := o.mux.Alive(serveSession)
	if err != nil {
		return err
	}
	_, detachedRuns := server.HolderPid(o.home)
	if serveAlive || detachedRuns || o.answers() {
		// A process in a window ends with the window. Any other process that holds the lock runs detached.
		if serveAlive {
			if err := o.mux.Stop(serveSession); err != nil {
				return err
			}
		} else if err := stopHeadless(o.home); err != nil {
			return err
		}
		if err := o.waitStopped(); err != nil {
			return err
		}
		stopped = append(stopped, "the sfy process")
	}
	// The check below must find a lead that an older sfy started under the old name.
	if err := o.moveToLead(); err != nil {
		return err
	}
	if o.headless {
		return o.restartHeadless(stopped, changes)
	}
	leadAlive, err := o.launcher.Alive(leadSession)
	if err != nil {
		return err
	}
	if err := reportList(o.out, "Stopped", stopped); err != nil {
		return err
	}
	started, _, err := o.ensure(false)
	if err != nil {
		return err
	}
	if err := report(o.out, started); err != nil {
		return err
	}
	if !leadAlive {
		return nil
	}
	return o.noteLead(changes)
}

// restartHeadless starts the new sfy process detached and starts no lead, as sfy up --headless does.
// It never asks whether the lead runs, because the new process skips the note for a lead that does not run.
func (o options) restartHeadless(stopped, changes []string) error {
	if err := reportList(o.out, "Stopped", stopped); err != nil {
		return err
	}
	if err := runHeadless(o); err != nil {
		return err
	}
	return o.noteLead(changes)
}

// noteLead tells the running lead that sfy restarted, what changed in the definition, and where to read a changed prompt.
// The request holds one sentence per line, so the sfy process can join the notes of several restarts.
func (o options) noteLead(changes []string) error {
	changed, err := lead.RecordPrompt(o.home, o.launcher.Rules, o.layers, o.config.QuickList)
	if err != nil {
		return err
	}
	note := append([]string{"sfy restarted."}, changes...)
	if changed {
		note = append(note, "Your prompt changed. Read the new text in "+lead.PromptPath(o.home)+" with the Read tool.")
	}
	// The new sfy process gives the note, so sfy types nothing into a busy pane.
	ans, err := o.call(protocol.Request{Command: "restarted", Body: strings.Join(note, "\n")})
	if err != nil {
		return err
	}
	if !ans.OK {
		return errors.New(ans.Error)
	}
	told := "Told the lead."
	if ans.Text != "" {
		told = ans.Text
	}
	_, err = fmt.Fprintln(o.out, told)
	return err
}

// waitStopped waits until the sfy session ended and the socket stops answering.
func (o options) waitStopped() error {
	deadline := time.Now().Add(o.wait)
	for {
		alive, err := o.mux.Alive(serveSession)
		if err != nil {
			return err
		}
		_, held := server.HolderPid(o.home)
		if !alive && !held && !o.answers() {
			return nil
		}
		if time.Now().After(deadline) {
			return ErrNotStopped
		}
		time.Sleep(o.poll)
	}
}

func reportList(out io.Writer, verb string, names []string) error {
	var err error
	switch len(names) {
	case 0:
	case 1:
		_, err = fmt.Fprintf(out, "%s %s.\n", verb, names[0])
	default:
		_, err = fmt.Fprintf(out, "%s %s and %s.\n", verb, names[0], names[1])
	}
	return err
}
