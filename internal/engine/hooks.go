package engine

import (
	"slices"
	"strings"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

// queueHook records a hook report for the next holder of e.mu, and answers without taking e.mu.
func (e *Engine) queueHook(req protocol.Request) protocol.Answer {
	cmd, _ := protocol.Lookup(req.Command)
	checked, err := e.checkCaller(req, cmd)
	if err == nil {
		_, err = e.hooks.Push(checked)
	}
	if err != nil {
		ans := protocol.Answer{Error: err.Error()}
		e.logAnswer(req, ans)
		return ans
	}
	e.startApplier()
	return protocol.Answer{OK: true, Text: e.hookAnswer(checked)}
}

// hookAnswer returns the text that answers a queued hook report.
// It is the denial reason for a permission report of an agent other than the lead, and empty for every other report.
func (e *Engine) hookAnswer(req protocol.Request) string {
	// A stale agent of a finished task gets the denial too, because its prompt would wait for nobody.
	if req.Command != "hook permission" || req.Caller.Agent == "lead" {
		return ""
	}
	if reportHoldsHashLine(req.ShellCommand) {
		return hashLineDenial
	}
	return permissionDenial
}

// reportHoldsHashLine reports whether command sends a report or a verdict in which a line after the first starts with "#".
func reportHoldsHashLine(command string) bool {
	if !strings.HasPrefix(command, "sfy report ") && !strings.HasPrefix(command, "sfy verdict ") {
		return false
	}
	lines := strings.Split(command, "\n")
	return slices.ContainsFunc(lines[1:], func(line string) bool {
		return strings.HasPrefix(strings.TrimSpace(line), "#")
	})
}

// startApplier runs a background applier unless one runs already.
func (e *Engine) startApplier() {
	if e.applying.CompareAndSwap(false, true) {
		e.runApplier(e.applyInBackground)
	}
}

// applyInBackground applies the waiting hook reports, so a report takes effect when no command or tick follows it.
func (e *Engine) applyInBackground() {
	for {
		e.lock()
		e.mu.Unlock()
		e.applying.Store(false)
		// A report that arrived before the store started no applier, so this one goes on.
		if e.hooks.Len() == 0 || !e.applying.CompareAndSwap(false, true) {
			return
		}
	}
}

// applyHooks runs the handler of each waiting hook report, oldest first. The caller holds e.mu.
// A report that fails or panics only goes to the log, because its hook already has the answer.
func (e *Engine) applyHooks() {
	for _, event := range e.hooks.Take() {
		req := event.Req
		err := Safely(func() error {
			_, err := queuedHooks[req.Command](e, req)
			return err
		})
		if err != nil {
			e.logf("hook %q of %s failed: %v", req.Command, req.Caller.Agent, err)
		}
	}
}
