package up

import (
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/provider/harness"
)

// configVersion is the version of the sfy config --json document. A change to a field's meaning or type needs a new version.
const configVersion = 1

// settingFact is the JSON object of one setting: its value and the file that set it last, or default.
type settingFact struct {
	Value  any    `json:"value"`
	Source string `json:"source"`
}

// harnessFact is the JSON object of one registered harness: its name and whether it can run the lead.
type harnessFact struct {
	Name string `json:"name"`
	Lead bool   `json:"lead"`
}

type configFile struct {
	Version  int                    `json:"version"`
	Factory  factoryFacts           `json:"factory"`
	Settings map[string]settingFact `json:"settings"`
	// Harnesses lists the registered harnesses in the order of their names.
	Harnesses []harnessFact `json:"harnesses"`
}

func harnessFacts(clients map[string]harness.Client) []harnessFact {
	var facts []harnessFact
	for _, name := range slices.Sorted(maps.Keys(clients)) {
		facts = append(facts, harnessFact{Name: name, Lead: clients[name].Lead})
	}
	return facts
}

// ShowConfigJSON prints the factory and the settings of ShowConfig as one JSON document.
// It reads files only and writes the warning line of each old name to stderr, as ShowConfig does.
func ShowConfigJSON(env func(string) string, stdout, stderr io.Writer) error {
	home, userHome := config.Home(env), env("HOME")
	cfg, proc, err := loadShownDefinition(home, userHome)
	if err != nil {
		return err
	}
	sources, err := config.Sources(home, userHome)
	if err != nil {
		return err
	}
	values, err := settingValues(cfg, proc)
	if err != nil {
		return err
	}
	old, err := config.OldNames(home, userHome)
	if err != nil {
		return err
	}
	file := configFile{Version: configVersion, Factory: factsOf(home, env), Settings: map[string]settingFact{}}
	for key, v := range values {
		source, ok := sources[key]
		if !ok {
			source = "default"
		}
		file.Settings[key] = settingFact{Value: v, Source: source}
	}
	file.Harnesses = harnessFacts(harness.Clients())
	if err := protocol.WriteJSON(stdout, file); err != nil {
		return err
	}
	for _, line := range old {
		if _, err := fmt.Fprintln(stderr, "sfy: warning: "+line); err != nil {
			return err
		}
	}
	return nil
}
