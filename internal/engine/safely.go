package engine

import (
	"errors"
	"fmt"
)

// ErrPanic is wrapped by the error that Safely returns when run panics.
var ErrPanic = errors.New("panic")

// Safely returns the error of run, or "panic: <value>" when run panics.
// Background work uses it so that one panic is logged and does not end the process.
func Safely(run func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%w: %v", ErrPanic, r)
		}
	}()
	return run()
}

// goSafely runs run through e.background and logs a panic with what, under the lock.
func (e *Engine) goSafely(what string, run func()) {
	e.background(func() {
		err := Safely(func() error {
			run()
			return nil
		})
		e.logBackground(what, err)
	})
}

// logBackground logs the error of a piece of background work under the lock. A nil error logs nothing.
func (e *Engine) logBackground(what string, err error) {
	if err == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.logf("%s failed: %v", what, err)
}
