package workspace

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/JacobJNilsson/simple-factory/internal/safegit"
	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// PasswordURLError reports a recorded push URL that holds a password, which the worker's push command would show.
type PasswordURLError struct {
	Task string
}

func (e *PasswordURLError) Error() string {
	return fmt.Sprintf("the recorded push URL of task %s holds a password", e.Task)
}

// PushCommand returns the one shell command that pushes the task branch to the task's recorded push URL, as a worker types it.
// It fails with a *NoPushURLError, a *PasswordURLError, a *safegit.GitFileError for a git link of another repo, or a *safegit.RuleTextError.
func (w *Workspaces) PushCommand(t task.Task) (string, error) {
	if t.PushURL == "" {
		return "", &NoPushURLError{Task: t.ID}
	}
	if u, err := url.Parse(t.PushURL); err == nil && u.User != nil {
		if _, ok := u.User.Password(); ok {
			return "", &PasswordURLError{Task: t.ID}
		}
	}
	repo, err := safegit.Find(w.RepoFolder(t.Repo))
	if err != nil {
		return "", err
	}
	if _, err := repo.Worktree(w.dir(t.ID)); err != nil {
		return "", err
	}
	argv, err := w.git.PushCommand(safegit.Push{URL: t.PushURL, Branch: w.BranchOf(t), Lease: t.Lease})
	if err != nil {
		return "", err
	}
	words := make([]string, len(argv))
	for i, word := range argv {
		words[i] = quoteWord(word)
	}
	return strings.Join(words, " "), nil
}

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

var safeWord = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// quoteWord returns s as one shell word: unchanged when it holds only safe characters, and in single quotes otherwise.
func quoteWord(s string) string {
	if safeWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
