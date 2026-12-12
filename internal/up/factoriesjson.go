package up

import (
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

// factoriesVersion is the version of the sfy factories --json document. A change to a field's meaning or type needs a new version.
const factoriesVersion = 1

// factoryFacts is the JSON object of one factory.
type factoryFacts struct {
	Name          string `json:"name"`
	Home          string `json:"home"`
	Folder        string `json:"folder"`
	Label         string `json:"label"`
	NamePrefix    string `json:"name_prefix"`
	SessionPrefix string `json:"session_prefix"`
}

type factoriesFile struct {
	Version   int            `json:"version"`
	Factories []factoryFacts `json:"factories"`
}

// factsOf reads the facts of the factory with the factory folder home.
func factsOf(home string, env func(string) string) factoryFacts {
	name, _ := config.Describe(home, env)
	return factoryFacts{
		Name:          name,
		Home:          home,
		Folder:        config.WorkFolder(home),
		Label:         config.LabelOf(home),
		NamePrefix:    config.NamePrefixOf(home),
		SessionPrefix: config.Prefix(home, env),
	}
}

// FactoriesJSON prints the factories of this machine as one JSON document.
// The list holds the default factory when its folder exists, each factory folder in name order, and the factory of SFY_HOME.
func FactoriesJSON(env func(string) string, stdout io.Writer) error {
	homes, err := config.FactoryFolders(env("HOME"))
	if err != nil {
		return err
	}
	if sfyHome := env("SFY_HOME"); sfyHome != "" && !slices.ContainsFunc(homes, func(h string) bool { return filepath.Clean(h) == filepath.Clean(sfyHome) }) {
		homes = append(homes, filepath.Clean(sfyHome))
	}
	file := factoriesFile{Version: factoriesVersion, Factories: []factoryFacts{}}
	for _, home := range homes {
		if st, err := os.Stat(home); err != nil || !st.IsDir() {
			continue
		}
		file.Factories = append(file.Factories, factsOf(home, env))
	}
	return protocol.WriteJSON(stdout, file)
}
