package engine

// MachineSlots counts the active tasks of the other factories on this machine, for the cap of max_workers_machine.
type MachineSlots interface {
	// Claim takes the machine's start lock and counts the other factories' active tasks.
	// A nil claim with a nil error means that another factory holds the lock.
	Claim() (*MachineClaim, error)
}

// MachineClaim holds the machine's start lock until Release.
// Release comes after the last worker start, so the next factory counts the new tasks.
type MachineClaim struct {
	// Others maps each other factory's name to its active tasks. A factory with none may be missing.
	Others  map[string]int
	Release func()
}
