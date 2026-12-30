package taskcheck

import (
	"context"
	"os"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/engine"
)

// Run runs command with sfy's own environment and no env file, and waits for its result.
func Run(ctx context.Context, dir, command string, timeout time.Duration, wrap Wrapper) engine.CheckResult {
	return runWith(ctx, dir, command, timeout, wrap, os.Environ())
}
