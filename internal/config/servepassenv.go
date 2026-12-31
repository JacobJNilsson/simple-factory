package config

import (
	"errors"
	"io/fs"
	"path/filepath"
)

// ServePassEnv returns the names of pass_env that the sfy process keeps from the environment that starts it.
// Only ~/.sfy, the factory folder home and its local layer count. A base or an override of the walk can be a folder of a repo,
// and a repo must not take a variable from the service. The nearest layer that sets the list wins, and a list of no layer is nil.
func ServePassEnv(home, userHome string) ([]string, error) {
	layers, err := Layers(home, userHome)
	if err != nil {
		return nil, err
	}
	counts := map[string]bool{}
	for _, dir := range []string{DefaultHome(userHome), home, filepath.Join(home, LocalLayer)} {
		counts[CanonicalPath(dir)] = true
	}
	merged := rawTable{}
	for _, dir := range layers {
		if !counts[CanonicalPath(dir)] {
			continue
		}
		paths, err := layerConfigFiles(dir)
		if err != nil {
			return nil, err
		}
		for _, path := range paths {
			raw, err := readTable(path)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			merged = mergeTables(merged, raw)
		}
	}
	// readTable refused a pass_env that is no list of strings.
	list, _ := merged["pass_env"].([]any)
	var names []string
	for _, v := range list {
		name, _ := v.(string)
		names = append(names, name)
	}
	return names, nil
}
