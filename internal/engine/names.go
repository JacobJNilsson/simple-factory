package engine

import (
	"fmt"

	"github.com/JacobJNilsson/simple-factory/internal/process"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// roundSession returns the name of a round session, as review-t4-2 for the reviewer of round 2 of task t4.
func roundSession(prefix, id string, round int) string {
	return fmt.Sprintf("%s-%s-%d", prefix, id, round)
}

// sessionKind maps a parsed session name to the kind of its agent.
func sessionKind(s process.Session) kind {
	if s.Reviewer {
		return reviewer
	}
	return worker
}

// kindOf reads the kind from a session name. Only the empty name is the operator. The old name of the lead reads as the lead.
func (e *Engine) kindOf(agent string) (kind, bool) {
	switch {
	case agent == "":
		return operator, true
	case protocol.AgentName(agent) == protocol.Lead:
		return lead, true
	}
	if id, ok := e.sess.proc.ParseSession(agent); ok {
		return sessionKind(id), true
	}
	return operator, false
}

// workerOf returns the session name of the worker of a task.
func (e *Engine) workerOf(t task.Task) string { return e.sess.workerOf(t) }

// reviewerOf returns the session name of the reviewer of the task's current round.
func (e *Engine) reviewerOf(t task.Task) string { return e.sess.reviewerOf(t) }

// allSessions returns every session that a task may have had: each task session, then each round session of rounds 0 to t.Round.
func (s *sessions) allSessions(t task.Task) []string {
	var names []string
	for _, o := range s.proc.SessionOwners() {
		if o.Session != process.SessionRound {
			names = append(names, o.SessionName+"-"+t.ID)
			continue
		}
		for r := 0; r <= t.Round; r++ {
			names = append(names, roundSession(o.SessionName, t.ID, r))
		}
	}
	return names
}
