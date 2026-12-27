package cli

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/pause"
)

// runPause runs sfy pause and sfy resume. Both change one file, so they need no sfy process.
func runPause(args []string, env func(string) string, stdout io.Writer) error {
	if len(args) != 1 {
		return &usageError{args[0] + " takes no arguments"}
	}
	if Restricted(env) {
		return ErrRestricted
	}
	// A lead has SFY_AGENT, or it registered itself and Agent finds its name.
	by := pause.Operator
	if env("SFY_AGENT") != "" || Agent(env) != "" {
		by = pause.Lead
	}
	home := config.Home(env)
	name, _ := config.Describe(home, env)
	if args[0] == "pause" {
		p, err := pause.Write(home, by, time.Now())
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "Factory %s is paused by %s. sfy starts no new worker. Running sessions end their turn and get no new text.\n", name, p.By)
		return err
	}
	if p, paused := pause.Read(home); paused && by == pause.Lead && p.By != pause.Lead {
		return errors.New("the operator paused this factory, so only the operator may resume it")
	}
	if err := pause.Remove(home); err != nil {
		return err
	}
	_, err := fmt.Fprintf(stdout, "Factory %s is not paused.\n", name)
	return err
}
