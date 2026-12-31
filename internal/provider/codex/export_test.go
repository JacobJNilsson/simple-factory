package codex

// NewForOS returns an adapter as if it ran on goos, for the preflight check.
func NewForOS(goos string) adapter { return adapter{goos: goos} }
