package safegit

// A scratch repo's config holds only what git init writes, so no setting of the task's repo reaches it.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScratchConfigLacksTheReposFilter(t *testing.T) {
	r := newRunner(filepath.Join(t.TempDir(), "git"), loginFiles(t, "", ""))
	main := t.TempDir()
	if _, err := r.run(main, Offline, nil, "init", "-q"); err != nil {
		t.Fatal(err)
	}
	repo, err := Find(main)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Shared(repo, Offline, "config", "filter.probe.clean", "echo committed"); err != nil {
		t.Fatal(err)
	}

	scratch, err := r.scratch(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(scratch) }()

	config, err := r.run(r.folder, Offline, nil, "config", "--file", filepath.Join(scratch, "config"), "--list")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(config, "filter.probe") {
		t.Errorf("the scratch config holds the repo's filter:\n%s", config)
	}
}
