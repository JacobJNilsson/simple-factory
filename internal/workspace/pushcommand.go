package workspace

import (
	"github.com/JacobJNilsson/simple-factory/internal/safegit"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// PushedSHA returns the sha of the task branch at the recorded push URL and in sfy's git folder.
// remote is "" when the push URL lacks the branch, and local is "" when the repo lacks it.
func (w *Workspaces) PushedSHA(t task.Task) (remote, local string, err error) {
	if t.PushURL == "" {
		return "", "", &NoPushURLError{Task: t.ID}
	}
	repo, err := safegit.Find(w.RepoFolder(t.Repo))
	if err != nil {
		return "", "", err
	}
	branch := w.BranchOf(t)
	if remote, err = w.git.RemoteSHA(t.PushURL, branch); err != nil {
		return "", "", err
	}
	local, err = branchTip(w.git, repo, branch)
	return remote, local, err
}
