package cli

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/pause"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/server"
)

// probeTimeout limits how long sfy pause waits for each sfy process.
const probeTimeout = 5 * time.Second

var errNoRight = errors.New("the lead of this factory may not pause or resume other factories. " +
	"The operator turns this on with sfy pause --allow-others in the folder of this factory")

// runPause runs sfy pause and sfy resume. Both change files, so they need no sfy process.
func runPause(args []string, env func(string) string, stdout, stderr io.Writer) error {
	if Restricted(env) {
		return ErrRestricted
	}
	// A lead has SFY_AGENT, or it registered itself and Agent finds its name.
	lead := env("SFY_AGENT") != "" || Agent(env) != ""
	pausing, rest := args[0] == "pause", args[1:]
	userHome := env("HOME")
	home := config.Home(env)
	name, _ := config.Describe(home, env)
	own := config.CanonicalPath(home)
	caller := pause.Pause{By: pause.Operator}
	if lead {
		caller = pause.Pause{By: pause.Lead, Factory: name}
	}
	mayReachOthers := !lead || pause.MayPauseOthers(home)
	if !mayReachOthers && len(rest) > 0 && rest[0] == "--all" {
		return errNoRight
	}
	switch {
	case len(rest) == 0:
	case pausing && len(rest) == 1 && (rest[0] == "--allow-others" || rest[0] == "--deny-others"):
		if lead {
			return errors.New("only the operator may give or take back this right")
		}
		may := rest[0] == "--allow-others"
		if err := pause.SetMayPauseOthers(home, may); err != nil {
			return err
		}
		_, err := fmt.Fprintf(stdout, "The lead of factory %s may pause other factories: %t.\n", name, may)
		return err
	case pausing && len(rest) == 1 && rest[0] == "--all":
		return pauseAll(env, caller, nil, stdout, stderr)
	case pausing && len(rest) == 3 && rest[0] == "--all" && rest[1] == "--except":
		return pauseAll(env, caller, strings.Split(rest[2], ","), stdout, stderr)
	case !pausing && len(rest) == 1 && rest[0] == "--all":
		return resumeAll(env, caller, stdout)
	case len(rest) == 1 && !strings.HasPrefix(rest[0], "-"):
		var ok bool
		name = rest[0]
		if home, ok = config.FactoryHome(userHome, name); !ok {
			return fmt.Errorf("no factory %s on this machine", name)
		}
		if !mayReachOthers && config.CanonicalPath(home) != own {
			return errNoRight
		}
	default:
		return &usageError{"wrong arguments for " + args[0]}
	}
	if pausing {
		caller.Since = time.Now()
		set, err := pause.Write(home, caller)
		if err != nil {
			return err
		}
		warnOld(home, env, stderr)
		_, err = fmt.Fprintf(stdout, "Factory %s is paused by %s. sfy starts no new worker. Running sessions end their turn and get no new text.\n", name, set.Who())
		return err
	}
	return resumeOne(home, userHome, name, caller, stdout)
}

// resumeOne ends each pause of the factory that the caller may end, and fails while another one still holds it.
func resumeOne(home, userHome, name string, caller pause.Pause, stdout io.Writer) error {
	if own, paused := pause.ReadOwn(home); paused && caller.Lifts(own) {
		if err := pause.Remove(home); err != nil {
			return err
		}
	}
	if all, paused := pause.ReadAll(userHome); paused && caller.Lifts(all) {
		if err := pause.Except(userHome, name); err != nil {
			return err
		}
	}
	if left, paused := pause.Read(home, userHome, name); paused {
		return fmt.Errorf("factory %s stays paused by %s, and a lead ends only a pause that the lead of its own factory set", name, left.Who())
	}
	_, err := fmt.Fprintf(stdout, "Factory %s is not paused.\n", name)
	return err
}

func pauseAll(env func(string) string, caller pause.Pause, except []string, stdout, stderr io.Writer) error {
	userHome := env("HOME")
	for _, name := range except {
		if _, ok := config.FactoryHome(userHome, name); !ok {
			return fmt.Errorf("no factory %s on this machine, so nothing is paused", name)
		}
	}
	caller.Since, caller.Except = time.Now(), except
	set, err := pause.WriteAll(userHome, caller)
	if err != nil {
		return err
	}
	homes, err := config.FactoryFolders(userHome)
	if err != nil {
		return err
	}
	for _, home := range homes {
		if name, _ := config.Describe(home, env); !slices.Contains(except, name) {
			warnOld(home, env, stderr)
		}
	}
	text := "All factories are paused by " + set.Who()
	if len(except) > 0 {
		text += ", except " + strings.Join(except, ", ")
	}
	_, err = fmt.Fprintf(stdout, "%s.\n", text)
	return err
}

// resumeAll ends the pause of all factories and lists the factories that have a pause of their own.
func resumeAll(env func(string) string, caller pause.Pause, stdout io.Writer) error {
	userHome := env("HOME")
	if all, paused := pause.ReadAll(userHome); paused && !caller.Lifts(all) {
		return fmt.Errorf("the pause of all factories is by %s, and a lead ends only a pause that the lead of its own factory set", all.Who())
	}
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
			text += fmt.Sprintf("Factory %s stays paused by %s.\n", name, own.Who())
		}
	}
	_, err = io.WriteString(stdout, text)
	return err
}

// warnOld names a running sfy process that does not confirm that it reads every pause file.
func warnOld(home string, env func(string) string, stderr io.Writer) {
	ans, err := server.CallWithin(filepath.Join(home, "sfy.sock"), protocol.Request{Command: protocol.PauseProbeCommand}, probeTimeout)
	var down *server.NotRunningError
	if ans.OK || errors.As(err, &down) {
		return
	}
	name, _ := config.Describe(home, env)
	_, _ = fmt.Fprintf(stderr, "sfy: the sfy process of factory %s may be older than this sfy and ignore the pause. Run sfy restart there.\n", name)
}
