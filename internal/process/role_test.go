package process_test

import (
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/process"
)

// An agent's harness and ends decide its role. A pair that Validate refuses has no role.
func TestAgentRole(t *testing.T) {
	type answers struct {
		role                   process.Role
		runsSession, holdsSlot bool
	}
	cases := []struct {
		harness, ends string
		want          answers
	}{
		{process.Claude, process.EndsDone, answers{process.RoleWork, true, true}},
		{process.Claude, process.EndsPushed, answers{process.RolePush, true, true}},
		{process.Claude, process.EndsVerdict, answers{process.RoleVerdict, true, true}},
		{process.Claude, process.EndsRelease, answers{process.RoleUnknown, false, false}},
		{process.Claude, process.EndsIntegrate, answers{process.RoleUnknown, false, false}},
		{process.Shell, process.EndsDone, answers{process.RoleShell, false, true}},
		{process.Shell, process.EndsPushed, answers{process.RoleUnknown, false, false}},
		{process.Shell, process.EndsVerdict, answers{process.RoleUnknown, false, false}},
		{process.Shell, process.EndsRelease, answers{process.RoleUnknown, false, false}},
		{process.Shell, process.EndsIntegrate, answers{process.RoleUnknown, false, false}},
		{process.Lead, process.EndsDone, answers{process.RoleUnknown, false, false}},
		{process.Lead, process.EndsPushed, answers{process.RoleUnknown, false, false}},
		{process.Lead, process.EndsVerdict, answers{process.RoleUnknown, false, false}},
		{process.Lead, process.EndsRelease, answers{process.RoleUnknown, false, false}},
		{process.Lead, process.EndsIntegrate, answers{process.RoleApprove, false, false}},
		{process.Operator, process.EndsDone, answers{process.RoleUnknown, false, false}},
		{process.Operator, process.EndsPushed, answers{process.RoleUnknown, false, false}},
		{process.Operator, process.EndsVerdict, answers{process.RoleUnknown, false, false}},
		{process.Operator, process.EndsRelease, answers{process.RoleHold, false, false}},
		{process.Operator, process.EndsIntegrate, answers{process.RoleUnknown, false, false}},
		// A missing agent is the zero Agent.
		{"", "", answers{process.RoleUnknown, false, false}},
	}
	for _, c := range cases {
		role := process.Agent{Harness: c.harness, Ends: c.ends}.Role()

		got := answers{role, role.RunsSession(), role.HoldsSlot()}
		if got != c.want {
			t.Errorf("harness %q with ends %q = %+v, want %+v", c.harness, c.ends, got, c.want)
		}
	}
}
