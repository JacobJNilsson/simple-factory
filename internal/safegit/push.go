package safegit

import (
	"os"
	"path/filepath"
)

// Push names one commit to push and the branch on the remote that takes it.
type Push struct {
	// URL is the remote to push to.
	URL string
	// SHA is the commit that the remote branch gets.
	SHA string
	// Branch is the branch name on the remote, without refs/heads/.
	Branch string
	// Lease is the sha that the remote branch must have before the push. An empty Lease means that the remote must lack the branch.
	Lease string
	// Plain pushes with neither force nor a lease, so the remote branch moves only forward. Lease is then unused.
	Plain bool
}

// Push pushes p.SHA from the objects of repo to refs/heads/<p.Branch> at p.URL. It moves no other ref and runs no hook.
// Git runs in a scratch repo in sfy's own folder, so no config of repo, such as its remotes or push settings, takes part.
func (r *Runner) Push(repo Repo, p Push) error {
	scratch, err := r.scratch(repo)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(scratch) }()
	ref := "refs/heads/" + p.Branch
	args := []string{"push", "-q"}
	if !p.Plain {
		args = append(args, "--force-with-lease="+ref+":"+p.Lease)
	}
	args = append(args, "--", p.URL, p.SHA+":"+ref)
	vars := []string{"GIT_DIR=" + scratch, "GIT_ALTERNATE_OBJECT_DIRECTORIES=" + filepath.Join(repo.Common, "objects")}
	_, err = r.run(scratch, networkOf(p.URL), vars, args...)
	return err
}
