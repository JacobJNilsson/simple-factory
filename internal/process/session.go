package process

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Session is what a session name of a worker or a reviewer tells: the owning agent, the task and, for a round session, the round.
type Session struct {
	Owner    string
	Task     string
	Round    int
	Reviewer bool
}

// taskPart matches the part of a session name after the prefix: the task id, then the round for a round session.
var taskPart = regexp.MustCompile(`^(t[0-9]+)(?:-([0-9]+))?$`)

// SessionOwners returns the claude agents that own a session, sorted, with each task session before each round session.
func (p Process) SessionOwners() []Agent {
	var task, round []Agent
	for _, name := range slices.Sorted(maps.Keys(p.Agents)) {
		a := p.Agents[name]
		switch {
		case !a.Role().RunsSession() || a.Like != "":
		case a.Session == SessionRound:
			round = append(round, a)
		default:
			task = append(task, a)
		}
	}
	return append(task, round...)
}

// ParseSession reads a session name of a worker or a reviewer against the session prefixes of the process.
func (p Process) ParseSession(name string) (Session, bool) {
	for _, o := range p.SessionOwners() {
		rest, ok := strings.CutPrefix(name, o.SessionName+"-")
		m := taskPart.FindStringSubmatch(rest)
		if !ok || m == nil || (m[2] != "") != (o.Session == SessionRound) {
			continue
		}
		round, _ := strconv.Atoi(m[2])
		return Session{Owner: o.Name, Task: m[1], Round: round, Reviewer: p.endsAtVerdict(o.Name)}, true
	}
	return Session{}, false
}

// endsAtVerdict reports whether an agent in the session of the agent owner ends at a verdict.
func (p Process) endsAtVerdict(owner string) bool {
	for _, a := range p.Agents {
		if a.Role() == RoleVerdict && p.Owner(a.Name).Name == owner {
			return true
		}
	}
	return false
}
