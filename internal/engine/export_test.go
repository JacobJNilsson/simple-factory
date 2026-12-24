package engine

// ApplyHooksInline makes Handle apply each hook report before it returns, so it waits for e's lock.
func ApplyHooksInline(e *Engine) {
	e.runApplier = func(apply func()) { apply() }
}

// HoldHooks collects in held the appliers that e would run in the background, so the test chooses when they run.
func HoldHooks(e *Engine, held *[]func()) {
	e.runApplier = func(apply func()) { *held = append(*held, apply) }
}
