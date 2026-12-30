package up

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/server"
)

// wantedBases returns the folders that sfy up adds to the bases of a factory, lowest first, after it checked each one.
// Those are the folders of --with in flags, and before them the folders of the key with when the factory is new.
// home is the factory folder, or empty when sfy is about to create one for the working folder cwd.
func wantedBases(userHome, home, cwd string, flags []string) ([]string, error) {
	fresh := home == ""
	if !fresh {
		_, err := os.Stat(home)
		fresh = errors.Is(err, fs.ErrNotExist)
		cwd = config.WorkFolder(home)
	}
	var key []string
	if fresh {
		var err error
		if key, err = config.MachineWith(userHome); err != nil {
			return nil, err
		}
		source := "with in " + filepath.Join(config.DefaultHome(userHome), "config.toml")
		if err := config.CheckNewBases(home, cwd, userHome, source, key); err != nil {
			return nil, err
		}
	}
	absolute := make([]string, len(flags))
	for i, dir := range flags {
		var err error
		if absolute[i], err = filepath.Abs(dir); err != nil {
			return nil, err
		}
	}
	if err := config.CheckNewBases(home, cwd, userHome, "--with", absolute); err != nil {
		return nil, err
	}
	return lastOfEach(append(key, absolute...)), nil
}

// lastOfEach returns dirs with each folder once, at its last place, so a later folder still wins over an earlier one.
func lastOfEach(dirs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, dir := range slices.Backward(dirs) {
		if key := config.CanonicalPath(dir); !seen[key] {
			seen[key] = true
			out = append(out, dir)
		}
	}
	slices.Reverse(out)
	return out
}

// listBases adds dirs to the bases of the factory folder home.
// When it adds one while the sfy process runs, it says on note that sfy restart applies the settings.
func listBases(home string, dirs []string, note io.Writer) error {
	added, err := config.AddBases(home, dirs)
	if err != nil {
		return err
	}
	if added && server.Listens(socket(home)) {
		_, _ = fmt.Fprintln(note, "sfy: the sfy process runs already, so the new settings apply after sfy restart.")
	}
	return nil
}
