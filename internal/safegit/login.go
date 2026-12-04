package safegit

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// loginKeys matches the keys that decide how git logs in to a remote and which proxy and certificate check it uses.
// Git prints section and key names in lower case.
const loginKeys = `^(core\.sshcommand|credential\.(.*\.)?helper|http\.(.*\.)?proxy|http\.(.*\.)?sslverify)$`

// configFiles names the system and global config files that readLogin reads.
// An empty name means git's own default file. Only tests set a name.
type configFiles struct{ system, global string }

// readLogin returns the operator's login settings from the system and then the global config file.
// The result is core.sshCommand with the last value or ssh, then an empty credential.helper, then each helper in file order.
// The empty value drops every helper that git read before, such as one from the repo's own config.
// The http proxy and certificate keys come back apart, in file order, because only a worker's push command uses them.
func readLogin(folder string, files configFiles) (login, push []setting, err error) {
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
			return nil, nil, err
		}
		for _, entry := range strings.Split(out, "\x00") {
			key, value, _ := strings.Cut(entry, "\n")
			switch {
			case key == "":
			case key == "core.sshcommand":
				sshCommand = value
			case strings.HasPrefix(key, "http."):
				push = append(push, setting{key, value})
			default:
				helpers = append(helpers, setting{key, value})
			}
		}
	}
	return append([]setting{{"core.sshCommand", sshCommand}}, helpers...), push, nil
}

// noMatch reports whether git config failed only because no key matched, which includes a missing file.
func noMatch(err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == 1
}
