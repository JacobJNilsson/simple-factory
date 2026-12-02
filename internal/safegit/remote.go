package safegit

import (
	"os"
	"strings"
)

// RemoteSHA returns the sha of refs/heads/<branch> on the remote at url, or "" when the remote lacks the branch.
// Git runs in a scratch repo in sfy's own folder, so no repo's config takes part.
func (r *Runner) RemoteSHA(url, branch string) (string, error) {
	scratch, err := r.emptyRepo()
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(scratch) }()
	ref := "refs/heads/" + branch
	out, err := r.run(scratch, networkOf(url), []string{"GIT_DIR=" + scratch}, "ls-remote", "--", url, ref)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(out, "\n") {
		if sha, name, _ := strings.Cut(line, "\t"); name == ref {
			return sha, nil
		}
	}
	return "", nil
}

// networkOf returns the network of a call whose remote is url: LocalRemote when url passes LocalURL, and Remote otherwise.
func networkOf(url string) Network {
	if LocalURL(url) {
		return LocalRemote
	}
	return Remote
}
