package up

import (
	"errors"
	"io"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/server"
)

// featuresVersion is the version of the sfy features --json document. A change to a field's meaning or type needs a new version.
const featuresVersion = 1

// buildTimeout limits how long sfy features waits for the running process.
const buildTimeout = 5 * time.Second

type featuresFile struct {
	Version int             `json:"version"`
	Binary  protocol.Build  `json:"binary"`
	Process *protocol.Build `json:"process"`
}

// Features prints the release and features of this binary and of the running sfy process as JSON.
// The process is null when no process runs or no factory is found.
func Features(env func(string) string, stdout io.Writer, release string) error {
	file := featuresFile{
		Version: featuresVersion,
		Binary:  protocol.Build{Release: release, Features: protocol.Features()},
		Process: runningBuild(env),
	}
	return protocol.WriteJSON(stdout, file)
}

// runningBuild asks the process of the factory that env finds. It returns nil when there is none to ask.
func runningBuild(env func(string) string) *protocol.Build {
	home, err := config.Lookup(env)
	if err != nil {
		return nil
	}
	build, err := server.AskBuild(socket(home), buildTimeout)
	var down *server.NotRunningError
	if errors.As(err, &down) {
		return nil
	}
	if err != nil {
		build = protocol.Build{}
	}
	if build.Features == nil {
		build.Features = []string{}
	}
	return &build
}
