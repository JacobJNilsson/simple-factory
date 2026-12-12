package taskcheck_test

import (
	"errors"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/taskcheck"
)

// panicRunner has no context, so preparing a command panics.
var panicRunner = taskcheck.Runner{Timeout: time.Minute}

func TestStartGivesDoneOneResultWithAnErrorWhenPreparingPanics(t *testing.T) {
	got := make(chan engine.CheckResult, 2)

	panicRunner.Start(t.TempDir(), "true", func(res engine.CheckResult) { got <- res })

	res := <-got
	if !errors.Is(res.Err, engine.ErrPanic) {
		t.Fatalf("want a panic error, got %v", res.Err)
	}
	time.Sleep(50 * time.Millisecond)
	if len(got) != 0 {
		t.Fatalf("done ran %d more times", len(got))
	}
}

func TestStartShellGivesDoneOneResultWithAnErrorWhenPreparingPanics(t *testing.T) {
	got := make(chan engine.CheckResult, 2)

	panicRunner.StartShell(engine.ShellSpec{Dir: t.TempDir(), Command: "true"}, func(res engine.CheckResult) { got <- res })

	res := <-got
	if !errors.Is(res.Err, engine.ErrPanic) {
		t.Fatalf("want a panic error, got %v", res.Err)
	}
	time.Sleep(50 * time.Millisecond)
	if len(got) != 0 {
		t.Fatalf("done ran %d more times", len(got))
	}
}
