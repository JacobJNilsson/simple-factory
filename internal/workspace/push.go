package workspace

import (
	"fmt"

	"github.com/JacobJNilsson/simple-factory/internal/safegit"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// NoPushURLError reports a task that has no recorded push URL, so sfy does not know where its branch goes.
type NoPushURLError struct {
	Task string
}

func (e *NoPushURLError) Error() string {
	return fmt.Sprintf("task %s has no recorded push URL", e.Task)
}

// Push pushes the task branch to the task's recorded push URL, with a lease on the task's Lease, and returns the pushed sha.
// A task without a record gives a *NoPushURLError, and a git link that does not belong to the task's repo gives a *safegit.GitFileError.
func (w *Workspaces) Push(t task.Task) (string, error) {
	if t.PushURL == "" {
		return "", &NoPushURLError{Task: t.ID}
	}
	repo, err := safegit.Find(w.RepoFolder(t.Repo))
	if err != nil {
		return "", err
	}
	if _, err := repo.Worktree(w.dir(t.ID)); err != nil {
		return "", err
	}
	branch := w.BranchOf(t)
	sha, err := branchTip(w.git, repo, branch)
	if err == nil && sha == "" {
		err = fmt.Errorf("the repo has no branch %s", branch)
	}
	if err != nil {
		return "", err
	}
	if err := w.git.Push(repo, safegit.Push{URL: t.PushURL, SHA: sha, Branch: branch, Lease: t.Lease}); err != nil {
		return "", err
	}
	return sha, nil
}
