package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/pause"
)

// runPause runs sfy pause and sfy resume. Both change files, so they need no sfy process.
func runPause(args []string, env func(string) string, stdout io.Writer) error {
	if Restricted(env) {
		return ErrRestricted
	}
	// A lead has SFY_AGENT, or it registered itself and Agent finds its name.
	lead := env("SFY_AGENT") != "" || Agent(env) != ""
	pausing, rest := args[0] == "pause", args[1:]
	if lead && len(rest) > 0 {
		return errors.New("a lead pauses and resumes only its own factory, so only the operator may name a factory or use --all")
	}
	userHome := env("HOME")
	home := config.Home(env)
	name, _ := config.Describe(home, env)
	switch {
	case len(rest) == 0:
	case pausing && len(rest) == 1 && rest[0] == "--all":
		return pauseAll(userHome, nil, stdout)
	case pausing && len(rest) == 3 && rest[0] == "--all" && rest[1] == "--except":
		return pauseAll(userHome, strings.Split(rest[2], ","), stdout)
	case !pausing && len(rest) == 1 && rest[0] == "--all":
		return resumeAll(env, stdout)
	case len(rest) == 1 && !strings.HasPrefix(rest[0], "-"):
		var ok bool
		name = rest[0]
		if home, ok = config.FactoryHome(userHome, name); !ok {
			return fmt.Errorf("no factory %s on this machine", name)
		}
	default:
		return &usageError{"wrong arguments for " + args[0]}
	}
	if pausing {
		by := pause.Operator
		if lead {
			by = pause.Lead
		}
		p, err := pause.Write(home, by, time.Now())
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "Factory %s is paused by %s. sfy starts no new worker. Running sessions end their turn and get no new text.\n", name, p.By)
		return err
	}
	return resumeOne(home, userHome, name, lead, stdout)
}

// resumeOne ends each pause of the factory that the caller may end, and fails while another one still holds it.
func resumeOne(home, userHome, name string, lead bool, stdout io.Writer) error {
	if own, paused := pause.ReadOwn(home); paused && (!lead || own.By == pause.Lead) {
		if err := pause.Remove(home); err != nil {
			return err
		}
	}
	if !lead {
		if err := pause.Except(userHome, name); err != nil {
			return err
		}
	}
	if _, paused := pause.Read(home, userHome, name); paused {
		return errors.New("the operator paused this factory, so only the operator may resume it")
	}
	_, err := fmt.Fprintf(stdout, "Factory %s is not paused.\n", name)
	return err
}

func pauseAll(userHome string, except []string, stdout io.Writer) error {
	for _, name := range except {
		if _, ok := config.FactoryHome(userHome, name); !ok {
			return fmt.Errorf("no factory %s on this machine, so nothing is paused", name)
		}
	}
	if err := pause.WriteAll(userHome, except, time.Now()); err != nil {
		return err
	}
	text := "All factories are paused"
	if len(except) > 0 {
		text += ", except " + strings.Join(except, ", ")
	}
	_, err := fmt.Fprintf(stdout, "%s.\n", text)
	return err
}

// resumeAll ends the pause of all factories and lists the factories that have a pause of their own.
func resumeAll(env func(string) string, stdout io.Writer) error {
	userHome := env("HOME")
	if err := pause.RemoveAll(userHome); err != nil {
		return err
	}
	homes, err := config.FactoryFolders(userHome)
	if err != nil {
		return err
	}
	text := "No pause of all factories remains.\n"
	for _, home := range homes {
		if own, paused := pause.ReadOwn(home); paused {
			name, _ := config.Describe(home, env)
			text += fmt.Sprintf("Factory %s stays paused by %s.\n", name, own.By)
		}
	}
	_, err = io.WriteString(stdout, text)
	return err
}
