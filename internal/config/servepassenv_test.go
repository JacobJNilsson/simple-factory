package config_test

// The sfy process keeps the names of pass_env only from the layers that no repo provides: ~/.sfy, the factory folder and local/.

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
)

func TestServePassEnvCountsOnlyTheLayersThatNoRepoProvides(t *testing.T) {
	const names = "pass_env = [\"GOCACHE\"]\n"
	tests := []struct {
		name string
		// file is the config file that names GOCACHE, relative to the user's home folder.
		file string
		want []string
	}{
		{"the machine folder", ".sfy/config.toml", []string{"GOCACHE"}},
		{"the factory folder", ".sfy/factories/acme/config.toml", []string{"GOCACHE"}},
		{"config.d of the factory folder", ".sfy/factories/acme/config.d/10.toml", []string{"GOCACHE"}},
		{"the local layer", ".sfy/factories/acme/local/config.toml", []string{"GOCACHE"}},
		{"a base", "base/config.toml", nil},
		{"an override of the walk", "acme/.sfy/config.toml", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := userHome(t)
			state := walkFactory(t, home, mkdir(t, home, "acme"))
			writeFile(t, filepath.Join(state, config.BasesFile), mkdir(t, home, "base")+"\n")
			writeFile(t, filepath.Join(home, tt.file), names)

			got, err := config.ServePassEnv(state, home)

			if err != nil || !slices.Equal(got, tt.want) {
				t.Errorf("ServePassEnv() = %q, %v, want %q", got, err, tt.want)
			}
		})
	}
}
