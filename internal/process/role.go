package process

// Role is the part that an agent plays in a task.
type Role int

// The roles of an agent.
const (
	// RoleUnknown is the role of a missing agent, and of an ends value that does not fit the harness.
	RoleUnknown Role = iota
	// RoleWork is a session agent that ends at done.
	RoleWork
	// RolePush is a session agent that ends at pushed.
	RolePush
	// RoleVerdict is a session agent that ends at verdict.
	RoleVerdict
	// RoleShell is a shell agent.
	RoleShell
	// RoleHold is an operator agent, which waits for sfy task release.
	RoleHold
	// RoleApprove is a lead agent, which waits for sfy task complete or sfy task integrate.
	RoleApprove
)

// Role returns the agent's role, which its harness and ends decide.
// Every harness other than shell, operator and lead counts as a session harness, and Validate refuses the unknown ones.
func (a Agent) Role() Role {
	switch {
	case a.Harness != Shell && a.Harness != Operator && a.Harness != Lead:
		return sessionRole(a.Ends)
	case a.Harness == Shell && a.Ends == EndsDone:
		return RoleShell
	case a.Harness == Operator && a.Ends == EndsRelease:
		return RoleHold
	case a.Harness == Lead && a.Ends == EndsIntegrate:
		return RoleApprove
	}
	return RoleUnknown
}

// sessionRole returns the role of a session agent with the given ends value.
func sessionRole(ends string) Role {
	switch ends {
	case EndsDone:
		return RoleWork
	case EndsPushed:
		return RolePush
	case EndsVerdict:
		return RoleVerdict
	}
	return RoleUnknown
}

// RunsSession reports whether an agent of this role runs in a session.
func (r Role) RunsSession() bool {
	return r == RoleWork || r == RolePush || r == RoleVerdict
}

// HoldsSlot reports whether an agent of this role holds a worker slot when its slot key is not set.
func (r Role) HoldsSlot() bool {
	return r.RunsSession() || r == RoleShell
}
