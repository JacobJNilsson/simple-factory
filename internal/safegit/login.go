package safegit

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// loginKeys matches the keys that decide how git logs in to a remote.
// Git prints section and key names in lower case.
const loginKeys = `^(core\.sshcommand|credential\.(.*\.)?helper)$`

// configFiles names the system and global config files that readLogin reads.
// An empty name means git's own default file, which for the global scope is the one in GIT_CONFIG_GLOBAL when baseEnv keeps it.
// Only tests set a name.
type configFiles struct{ system, global string }

// readLogin returns the operator's login settings from the system and then the global config file.
// The result is core.sshCommand with the last value or ssh, then an empty credential.helper, then each helper in file order.
// The empty value drops every helper that git read before, such as one from the repo's own config.
func readLogin(folder string, files configFiles) (login []setting, err error) {
	sshCommand := "ssh"
	helpers := []setting{{"credential.helper", ""}}
	for _, scope := range []struct{ option, variable, file string }{
		{"--system", "GIT_CONFIG_SYSTEM", files.system},
		{"--global", "GIT_CONFIG_GLOBAL", files.global},
	} {
		// The ceiling keeps git from taking a repo above sfy's own folder as the current repo.
		env := append(baseEnv(os.Environ()), "GIT_CEILING_DIRECTORIES="+filepath.Dir(folder))
		if scope.file != "" {
			env = append(env, scope.variable+"="+scope.file)
		}
		out, err := start(folder, env, []string{"config", scope.option, "--includes", "-z", "--get-regexp", loginKeys})
		if err != nil && !noMatch(err) {
			return nil, err
		}
		for _, entry := range strings.Split(out, "\x00") {
			key, value, _ := strings.Cut(entry, "\n")
			switch key {
			case "":
			case "core.sshcommand":
				sshCommand = value
			default:
				helpers = append(helpers, setting{key, value})
			}
		}
	}
	return append([]setting{{"core.sshCommand", sshCommand}}, helpers...), nil
}

// noMatch reports whether git config failed only because no key matched, which includes a missing file.
func noMatch(err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == 1
}
