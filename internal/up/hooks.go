package up

import (
	"fmt"
	"io"

	"github.com/JacobJNilsson/simple-factory/internal/provider/harness"
)

// InstallHooks adds sfy's hooks to the user's agent settings, so a registered agent gets them.
// It prints what it changed. The hooks act only for the registered session.
func InstallHooks(env func(string) string, stdout io.Writer) error {
	bin, err := runningBinary()
	if err != nil {
		return err
	}
	return installHooks(env, bin, stdout)
}

func installHooks(env func(string) string, bin string, stdout io.Writer) error {
	// The command runs without a factory, so no config names a provider. The harness tests prove that this lookup succeeds.
	client, _ := harness.Lookup(harness.Default)
	path, changes, err := client.InstallHooks(env, bin)
	if err != nil {
		return err
	}
	if len(changes) == 0 {
		_, err = fmt.Fprintf(stdout, "The sfy hooks are already in %s. Nothing changed.\n", path)
		return err
	}
	if _, err := fmt.Fprintf(stdout, "Changed %s:\n", path); err != nil {
		return err
	}
	for _, c := range changes {
		if _, err := fmt.Fprintf(stdout, "- %s\n", c); err != nil {
			return err
		}
	}
	return nil
}
