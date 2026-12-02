package workspace

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/JacobJNilsson/simple-factory/internal/safegit"
)

// originPushURL returns the first push URL of origin in the task's repo, or "" when the repo has no origin.
// A relative path becomes absolute from the repo's top folder. A URL repo gets its clone or fetch first.
func (w *Workspaces) originPushURL(repo string) (string, error) {
	found, err := w.repository(repo)
	if err != nil {
		return "", err
	}
	remotes, err := w.git.Shared(found, safegit.Offline, "remote")
	if err != nil || !slices.Contains(strings.Fields(remotes), "origin") {
		return "", err
	}
	out, err := w.git.Shared(found, safegit.Offline, "remote", "get-url", "--push", "origin")
	if err != nil {
		return "", err
	}
	url, _, _ := strings.Cut(out, "\n")
	if !remoteForm(url) {
		url = filepath.Join(found.Root, url)
	}
	return url, nil
}

// remoteForm reports whether url is an absolute path, holds ://, or has git's host:path form, with a colon before any slash.
func remoteForm(url string) bool {
	host, _, ok := strings.Cut(url, ":")
	return filepath.IsAbs(url) || strings.Contains(url, "://") || (ok && host != "" && !strings.Contains(host, "/"))
}
