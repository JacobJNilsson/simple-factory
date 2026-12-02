package workspace

import (
	"errors"
	"strings"
	"unicode"

	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// checkURL refuses an empty URL, a control character, a leading - and a URL in no remote form.
func checkURL(url string) error {
	switch {
	case url == "":
		return errors.New("the URL is empty")
	case strings.ContainsFunc(url, unicode.IsControl):
		return errors.New("the URL holds a control character")
	case strings.HasPrefix(url, "-"):
		return errors.New("the URL starts with -")
	case !remoteForm(url):
		return errors.New("the URL must be an absolute path, hold ://, or have the form host:path")
	}
	return nil
}

// ConfirmRemote checks url and returns the sha that the task's branch has at url, or "" when url lacks the branch.
// git does not run for a URL that checkURL refuses.
func (w *Workspaces) ConfirmRemote(t task.Task, url string) (string, error) {
	if err := checkURL(url); err != nil {
		return "", err
	}
	return w.git.RemoteSHA(url, w.BranchOf(t))
}
