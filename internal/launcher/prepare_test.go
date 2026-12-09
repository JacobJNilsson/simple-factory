package launcher

// The launcher reads a session's role prompt from the layers and gives it to the adapter.
// A session whose prompt it cannot read never reaches the adapter.

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/provider"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

// layerWith returns a layer folder that holds prompts/<name>.md for each name of texts.
func layerWith(t *testing.T, texts map[string]string) string {
	t.Helper()
	layer := t.TempDir()
	err := os.Mkdir(filepath.Join(layer, "prompts"), 0o755)
	if err != nil {
		t.Fatalf("Mkdir: %s", err)
	}
	for name, text := range texts {
		err = os.WriteFile(filepath.Join(layer, "prompts", name+".md"), []byte(text), 0o600)
		if err != nil {
			t.Fatalf("WriteFile: %s", err)
		}
	}
	return layer
}

func TestLeadCommandGivesTheAdapterTheLeadsRole(t *testing.T) {
	p := &fakeProvider{}
	o := testOptions(p, nil)
	o.Home = t.TempDir()
	o.Layers = []string{layerWith(t, map[string]string{"lead": "Lead the factory.\n", "lead-memory": "Keep notes.\n"})}
	spec := session.Spec{Name: "lead", Kind: "lead"}

	_, _, err := WithAdapters(&fakeMux{}, o).LeadCommand(spec)
	if err != nil {
		t.Fatalf("LeadCommand: %s", err)
	}

	folder := filepath.Join(o.Home, "sessions", "lead")
	want := provider.Session{Spec: spec, Role: "Lead the factory.\n\nKeep notes.\n", Folder: folder}
	if !reflect.DeepEqual(p.prepared, want) {
		t.Fatalf("session %+v, want %+v", p.prepared, want)
	}
	// The adapter creates the folder, after it checks the spec.
	_, err = os.Stat(folder)
	if !os.IsNotExist(err) {
		t.Errorf("Stat of the session folder: %v, want no folder", err)
	}
}

func TestTheAdapterGetsTheRolePrompt(t *testing.T) {
	p := &fakeProvider{}

	err := testLauncher(t, &fakeMux{}, p, nil).Start(session.Spec{Name: "worker-t1", Kind: "worker"})
	if err != nil {
		t.Fatalf("Start: %s", err)
	}

	if got := p.prepared.Role; !strings.HasPrefix(got, "# Worker") {
		t.Errorf("role starts %.20q", got)
	}
}

func TestTheRoleHasTheRepoPartOnlyForATaskWithARepo(t *testing.T) {
	p := &fakeProvider{}
	l := testLauncher(t, &fakeMux{}, p, nil)

	err := l.Start(session.Spec{Name: "worker-t1", Kind: "worker"})
	if err != nil {
		t.Fatalf("Start without a repo: %s", err)
	}
	plain := p.prepared.Role
	err = l.Start(session.Spec{Name: "worker-t1", Kind: "worker", HasRepo: true})
	if err != nil {
		t.Fatalf("Start with a repo: %s", err)
	}
	withRepo := p.prepared.Role

	if strings.Contains(plain, "git push origin") {
		t.Error("a task with no repo gets push steps")
	}
	if !strings.Contains(withRepo, "git push origin") {
		t.Error("a task with a repo lacks push steps")
	}
}

func TestWorkerPromptNamesTheTaskBranchInItsPush(t *testing.T) {
	p := &fakeProvider{}
	spec := session.Spec{Name: "worker-t1", Kind: "worker", HasRepo: true, Branch: "fix/refuse-packaging-writes"}

	err := testLauncher(t, &fakeMux{}, p, nil).Start(spec)
	if err != nil {
		t.Fatalf("Start: %s", err)
	}

	prompt := p.prepared.Role
	if !strings.Contains(prompt, "`git push origin fix/refuse-packaging-writes`") || strings.Contains(prompt, "<branch>") {
		t.Errorf("the prompt does not name the branch in its push:\n%s", prompt)
	}
}

func TestAnAgentSessionTakesThePromptOfItsRole(t *testing.T) {
	p := &fakeProvider{}
	o := testOptions(p, nil)
	o.Layers = []string{layerWith(t, map[string]string{"loader": "Load the source.\n"})}
	spec := session.Spec{Name: "loader-t1", Kind: "worker", Role: "loader", RepoRole: "worker-repo", HasRepo: true}

	err := WithAdapters(&fakeMux{}, o).Start(spec)
	if err != nil {
		t.Fatalf("Start: %s", err)
	}

	if role := p.prepared.Role; !strings.HasPrefix(role, "Load the source.\n\n## Your task has a repo") {
		t.Fatalf("role = %q, want the loader prompt and then the repo part", role)
	}
}

func TestAnAgentSessionWithoutAPromptFileFails(t *testing.T) {
	m, p := &fakeMux{}, &fakeProvider{}

	err := testLauncher(t, m, p, nil).Start(session.Spec{Name: "loader-t1", Kind: "worker", Role: "loader"})

	if err == nil || len(p.specs) != 0 || len(m.starts) != 0 {
		t.Fatalf("err %v, commands %d, starts %v, want an error before the adapter", err, len(p.specs), m.starts)
	}
}
