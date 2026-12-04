package safegit

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// RuleTextError says that a word of the push command cannot go into a permission rule, so sfy builds no command.
type RuleTextError struct {
	// Word is the word or the config key that a rule cannot hold.
	Word string
	// Reason says which character or form of Word breaks the rule.
	Reason string
}

func (e *RuleTextError) Error() string {
	return fmt.Sprintf("the push command cannot go into a permission rule: %q %s", e.Word, e.Reason)
}

// PushCommand returns the argv of the one push that a worker may run, starting with git.
// It pushes refs/heads/<p.Branch> of the worker's repo to the same branch at p.URL and ignores p.SHA.
// The -c options and --no-verify keep the repo's hooks and its login and transport settings out of the push.
// The lease option follows p.Plain and p.Lease as in Push, so an empty Lease requires that the remote lacks the branch.
func (r *Runner) PushCommand(p Push) ([]string, error) {
	if r.loginErr != nil {
		return nil, fmt.Errorf("git push: read the login settings: %w", r.loginErr)
	}
	settings, err := r.pushSettings(p.URL)
	if err != nil {
		return nil, err
	}
	ref := "refs/heads/" + p.Branch
	push := []string{"push", "--no-verify"}
	if !p.Plain {
		push = append(push, "--force-with-lease="+ref+":"+p.Lease)
	}
	return ruleCommand(settings, append(push, "--", p.URL, ref+":"+ref))
}

// pushSettings returns the -c settings of a push to url: the fixed keys, the operator's login, then the http keys of an http URL.
func (r *Runner) pushSettings(url string) ([]setting, error) {
	scheme := schemeOf(url)
	settings := []setting{
		{"core.hooksPath", "/dev/null"},
		{"core.fsmonitor", "false"},
		{"core.askPass", ""},
		{"protocol.allow", "never"},
		{"protocol.ext.allow", "never"},
		{"protocol.fd.allow", "never"},
		{"protocol.file.allow", "never"},
		{"protocol." + scheme + ".allow", "always"},
		{"push.gpgSign", "false"},
		{"push.followTags", "false"},
		{"push.recurseSubmodules", "no"},
		{"push.pushOption", ""},
	}
	settings = append(settings, r.login...)
	if scheme != "http" && scheme != "https" {
		return settings, nil
	}
	http, err := r.httpSettings(url)
	if err != nil {
		return nil, err
	}
	return append(settings, http...), nil
}

// ruleCommand returns git with each setting as a -c option, then the words of push.
// It fails with a *RuleTextError when a word cannot go into a permission rule.
func ruleCommand(settings []setting, push []string) ([]string, error) {
	argv := []string{"git"}
	for _, s := range settings {
		if strings.Contains(s.key, "=") {
			return nil, &RuleTextError{Word: s.key, Reason: "is a config key with =, which -c cannot carry"}
		}
		argv = append(argv, "-c", s.key+"="+s.value)
	}
	argv = append(argv, push...)
	for _, word := range argv {
		if strings.ContainsAny(word, "()*") || strings.ContainsFunc(word, unicode.IsControl) {
			return nil, &RuleTextError{Word: word, Reason: "holds (, ), * or a control character"}
		}
	}
	return argv, nil
}

// schemeOf returns the transport of url as protocol.<name>.allow names it: file for a local path, ssh for the host:path form.
func schemeOf(url string) string {
	if LocalURL(url) {
		return "file"
	}
	if scheme, _, found := strings.Cut(url, "://"); found {
		return scheme
	}
	return "ssh"
}

// httpSettings returns the http keys for url that override every http key of the repo's config.
// The proxy and the certificate check keep the values that the operator's files give for url.
func (r *Runner) httpSettings(url string) ([]setting, error) {
	proxy, err := r.operatorValue("http.proxy", url, "")
	if err != nil {
		return nil, err
	}
	sslVerify, err := r.operatorValue("http.sslVerify", url, "true")
	if err != nil {
		return nil, err
	}
	prefix := "http." + url + "."
	return []setting{
		{prefix + "proxy", proxy},
		{prefix + "curloptResolve", ""},
		{prefix + "extraHeader", ""},
		{prefix + "cookieFile", ""},
		{prefix + "saveCookies", "false"},
		{prefix + "sslVerify", sslVerify},
	}, nil
}

// operatorValue returns the value of key that the operator's http keys give for url, or fallback when none matches.
// Git itself picks the most specific key for url, with no config file and no repo in the call.
func (r *Runner) operatorValue(key, url, fallback string) (string, error) {
	env := append(environment(os.Environ(), r.pushLogin), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CEILING_DIRECTORIES="+filepath.Dir(r.folder))
	out, err := start(r.folder, env, []string{"config", "--get-urlmatch", key, url})
	if noMatch(err) {
		return fallback, nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(out, "\n"), nil
}
