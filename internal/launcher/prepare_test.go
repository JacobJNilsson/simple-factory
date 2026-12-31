package launcher

// The launcher reads a session's role prompt from the layers and gives it to the adapter.
// A session whose prompt it cannot read never reaches the adapter.
// It then gives the session a token and runs the adapter's argv through sfy run, with the session's environment in a file.
// A worker or a reviewer sees only the listed variables of sfy's environment, so no secret reaches it.

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/envrun/envruntest"
	"github.com/JacobJNilsson/simple-factory/internal/identity"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/provider"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

func workerSpec() session.Spec {
	return session.Spec{Name: "worker-t1", Kind: "worker", Task: "t1"}
}

func reviewerSpec() session.Spec {
	return session.Spec{Name: "review-t1-1", Kind: "reviewer", Task: "t1"}
}

// argvOf returns the argv that a Launcher with o runs for spec.
// The lead's comes from LeadCommand, because a started lead must also prove its start.
func argvOf(t *testing.T, o Options, spec session.Spec) []string {
	t.Helper()
	m := &fakeMux{}
	l := WithAdapters(m, o)
	if spec.Kind == "lead" {
		argv, _, err := l.LeadCommand(spec)
		if err != nil {
			t.Fatalf("LeadCommand: %s", err)
		}
		return argv
	}
	err := l.Start(spec)
	if err != nil {
		t.Fatalf("Start: %s", err)
	}
	return m.command
}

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
	o := testOptions(t, p, nil)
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
	o := testOptions(t, p, nil)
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

func TestARefusedSessionGetsNoFolder(t *testing.T) {
	refused := errors.New("refused")
	m := &fakeMux{}
	o := testOptions(t, &fakeProvider{refuse: refused}, nil)

	err := WithAdapters(m, o).Start(workerSpec())

	if !errors.Is(err, refused) || len(m.starts) != 0 {
		t.Fatalf("err %v, starts %v, want the adapter's error and no start", err, m.starts)
	}
	// The adapter creates the folder, after it checks the spec.
	_, err = os.Stat(filepath.Join(o.Home, "sessions", "worker-t1"))
	if !os.IsNotExist(err) {
		t.Errorf("Stat of the session folder: %v, want no folder", err)
	}
}

func TestLeadCommandWrapsTheArgvWithTheLeadsIdentityAndToken(t *testing.T) {
	o := testOptions(t, &fakeProvider{}, nil)

	argv, _, err := WithAdapters(&fakeMux{}, o).LeadCommand(session.Spec{Name: "lead", Kind: "lead"})
	if err != nil {
		t.Fatalf("LeadCommand: %s", err)
	}

	c := envruntest.Parse(t, argv)
	if !slices.Contains(c.Env, "SFY_AGENT=lead") {
		t.Errorf("env lacks SFY_AGENT=lead: %v", c.Env)
	}
	if (identity.Folder{Home: o.Home}).Token("lead") == "" {
		t.Error("the lead has no token file")
	}
}

func TestWorkerAndReviewerArgvUseTheCleanFlag(t *testing.T) {
	for _, spec := range []session.Spec{workerSpec(), reviewerSpec()} {
		c := envruntest.Parse(t, argvOf(t, testOptions(t, &fakeProvider{}, nil), spec))

		if c.Bin != testBin || !c.Clean {
			t.Errorf("%s: bin %q, clean %v", spec.Kind, c.Bin, c.Clean)
		}
	}
}

func TestLeadArgvKeepsTheInheritedEnvironment(t *testing.T) {
	c := envruntest.Parse(t, argvOf(t, testOptions(t, &fakeProvider{}, nil), leadSpec))

	if c.Bin != testBin || c.Clean {
		t.Errorf("bin %q, clean %v", c.Bin, c.Clean)
	}
}

func TestWorkerEnvKeepsListedVariablesAndDropsSecrets(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "secret")
	t.Setenv("ANTHROPIC_API_KEY", "secret")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "secret")
	t.Setenv("SFY_OTHER", "secret")
	t.Setenv("MY_PASS", "kept")
	t.Setenv("LC_ALL", "C")
	t.Setenv("AGENT_CONFIG_DIR", "/cfg")
	t.Setenv("SSH_AUTH_SOCK", "/tmp/agent.sock")
	t.Setenv("HOME", "/h")
	o := testOptions(t, &fakeProvider{keep: []string{"AGENT_CONFIG_DIR"}}, nil)
	// No SFY_ variable passes, also when a list names it.
	o.PassEnv = []string{"MY_PASS", "SFY_OTHER"}

	for _, spec := range []session.Spec{workerSpec(), reviewerSpec()} {
		c := envruntest.Parse(t, argvOf(t, o, spec))

		for _, e := range c.Env {
			if strings.HasSuffix(e, "=secret") {
				t.Errorf("%s env holds %q", spec.Kind, e)
			}
		}
		for _, want := range []string{"MY_PASS=kept", "LC_ALL=C", "AGENT_CONFIG_DIR=/cfg", "SSH_AUTH_SOCK=/tmp/agent.sock", "HOME=/h"} {
			if !slices.Contains(c.Env, want) {
				t.Errorf("%s env lacks %s: %v", spec.Kind, want, c.Env)
			}
		}
	}
}

func TestAVariableThatTheAdapterDropsNeverReachesAWorker(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "/tmp/agent.sock")
	o := testOptions(t, &fakeProvider{drop: []string{"SSH_AUTH_SOCK"}}, nil)
	o.PassEnv = []string{"SSH_AUTH_SOCK"}

	c := envruntest.Parse(t, argvOf(t, o, workerSpec()))

	if slices.Contains(c.Env, "SSH_AUTH_SOCK=/tmp/agent.sock") {
		t.Errorf("env holds the dropped variable: %v", c.Env)
	}
}

func TestAWorkerGetsGitConfigGlobalOnlyWhenPassEnvNamesIt(t *testing.T) {
	t.Setenv("GOCACHE", "/cache")
	t.Setenv("GIT_CONFIG_GLOBAL", "/gitconfig")
	o := testOptions(t, &fakeProvider{}, nil)
	o.PassEnv = []string{"GOCACHE"}

	c := envruntest.Parse(t, argvOf(t, o, workerSpec()))

	if !slices.Contains(c.Env, "GOCACHE=/cache") || slices.Contains(c.Env, "GIT_CONFIG_GLOBAL=/gitconfig") {
		t.Errorf("env %v, want GOCACHE and no GIT_CONFIG_GLOBAL", c.Env)
	}
}

func TestAnAgentsOwnPassEnvReplacesTheFactoryList(t *testing.T) {
	t.Setenv("FACTORY_VAR", "f")
	t.Setenv("AGENT_VAR", "a")
	o := testOptions(t, &fakeProvider{}, nil)
	o.PassEnv = []string{"FACTORY_VAR"}
	spec := workerSpec()
	spec.PassEnv = &[]string{"AGENT_VAR"}

	c := envruntest.Parse(t, argvOf(t, o, spec))

	if !slices.Contains(c.Env, "AGENT_VAR=a") || slices.Contains(c.Env, "FACTORY_VAR=f") {
		t.Errorf("env %v, want the agent's list and not the factory's", c.Env)
	}
}

func TestArgvHoldsNoEnvironmentValue(t *testing.T) {
	for _, a := range argvOf(t, testOptions(t, &fakeProvider{}, nil), workerSpec()) {
		if strings.HasPrefix(a, "SFY_") || strings.HasPrefix(a, "PATH=") {
			t.Errorf("argv holds a value: %s", a)
		}
	}
}

func TestEnvHoldsTheAgentIdentity(t *testing.T) {
	o := testOptions(t, &fakeProvider{}, nil)

	c := envruntest.Parse(t, argvOf(t, o, workerSpec()))

	for _, want := range []string{"SFY_AGENT=worker-t1", "SFY_TASK=t1", "SFY_HOME=" + o.Home} {
		if !slices.Contains(c.Env, want) {
			t.Errorf("env lacks %s: %v", want, c.Env)
		}
	}
}

func TestEnvFileIsPrivate(t *testing.T) {
	c := envruntest.Parse(t, argvOf(t, testOptions(t, &fakeProvider{}, nil), workerSpec()))

	info, err := os.Stat(c.File)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("env file %v, %v", info, err)
	}
}

func TestEnvFileIsInsideTheSessionFolder(t *testing.T) {
	o := testOptions(t, &fakeProvider{}, nil)

	c := envruntest.Parse(t, argvOf(t, o, workerSpec()))

	if filepath.Dir(c.File) != filepath.Join(o.Home, "sessions", "worker-t1") {
		t.Errorf("env file %s", c.File)
	}
}

func TestEnvPutsTheSfyBinaryFolderFirstOnThePath(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin")

	c := envruntest.Parse(t, argvOf(t, testOptions(t, &fakeProvider{}, nil), workerSpec()))

	if !slices.Contains(c.Env, "PATH=/opt/sfy:/usr/bin:/bin") {
		t.Errorf("env %v", c.Env)
	}
}

func TestLeadEnvOmitsTheTask(t *testing.T) {
	c := envruntest.Parse(t, argvOf(t, testOptions(t, &fakeProvider{}, nil), leadSpec))

	for _, a := range c.Env {
		if strings.HasPrefix(a, "SFY_TASK=") {
			t.Errorf("env has %s", a)
		}
	}
}

func TestTheSessionTokenStaysOutOfTheEnvironmentAndArgv(t *testing.T) {
	for _, spec := range []session.Spec{workerSpec(), reviewerSpec(), leadSpec} {
		o := testOptions(t, &fakeProvider{}, nil)
		argv := argvOf(t, o, spec)
		c := envruntest.Parse(t, argv)
		token := identity.Folder{Home: o.Home}.Token(spec.Name)
		file, err := os.ReadFile(c.File)
		if err != nil {
			t.Fatalf("ReadFile: %s", err)
		}

		if token == "" {
			t.Fatalf("%s has no token file", spec.Name)
		}
		if strings.Contains(string(file), "SFY_TOKEN=") || strings.Contains(string(file), token) {
			t.Errorf("the env file of %s holds the token", spec.Name)
		}
		if strings.Contains(strings.Join(argv, " "), token) {
			t.Errorf("the argv of %s holds the token", spec.Name)
		}
	}
}

// tempDirs gives each session the folder /folders/<name>, or fails with err.
type tempDirs struct{ err error }

func (d tempDirs) For(name string) (string, error) { return "/folders/" + name, d.err }

func TestOnlyWorkersAndReviewersGetTheirOwnTMPDIRInPlaceOfSfys(t *testing.T) {
	tests := []struct {
		spec    session.Spec
		tempDir string
		tmpdirs []string
	}{
		{spec: workerSpec(), tempDir: "/folders/worker-t1", tmpdirs: []string{"TMPDIR=/folders/worker-t1"}},
		// The lead keeps what sfy run inherits, so its file names no TMPDIR.
		{spec: leadSpec, tempDir: "", tmpdirs: nil},
	}
	for _, tc := range tests {
		t.Run(tc.spec.Name, func(t *testing.T) {
			p := &fakeProvider{}
			o := testOptions(t, p, nil)
			o.TempDirs = tempDirs{}
			// The test sets it after testOptions, because t.TempDir reads TMPDIR.
			t.Setenv("TMPDIR", "/tmp/of-sfy")

			c := envruntest.Parse(t, argvOf(t, o, tc.spec))

			tmpdirs := slices.DeleteFunc(c.Env, func(e string) bool { return !strings.HasPrefix(e, "TMPDIR=") })
			if p.prepared.TempDir != tc.tempDir || !slices.Equal(tmpdirs, tc.tmpdirs) {
				t.Errorf("TempDir %q and %q, want %q and %q", p.prepared.TempDir, tmpdirs, tc.tempDir, tc.tmpdirs)
			}
		})
	}
}

func TestASessionWithoutItsTempFolderDoesNotStart(t *testing.T) {
	full := errors.New("mkdir /folders: no space left")
	m := &fakeMux{}
	o := testOptions(t, &fakeProvider{}, nil)
	o.TempDirs = tempDirs{err: full}

	err := WithAdapters(m, o).Start(workerSpec())

	if !errors.Is(err, full) || len(m.starts) != 0 {
		t.Fatalf("err %v, starts %v, want the folder's error and no start", err, m.starts)
	}
}

type reportSockets struct{ dir *string }

func (r reportSockets) Listen(_ session.Spec, dir string) (string, error) {
	*r.dir = dir
	return dir + "/sfy.sock", nil
}

func TestASessionWhoseProviderAsksForAReportSocketGetsItsPath(t *testing.T) {
	var dir string
	o := testOptions(t, &fakeProvider{reportSocket: true}, nil)
	o.TempDirs, o.Reports = tempDirs{}, reportSockets{&dir}

	c := envruntest.Parse(t, argvOf(t, o, workerSpec()))

	if dir != "/folders/worker-t1" || !slices.Contains(c.Env, "SFY_REPORT_SOCKET=/folders/worker-t1/sfy.sock") {
		t.Errorf("socket in %q, env %v", dir, c.Env)
	}
}

func TestEverySessionRecordsItsProcess(t *testing.T) {
	for _, spec := range []session.Spec{workerSpec(), reviewerSpec(), leadSpec} {
		if c := envruntest.Parse(t, argvOf(t, testOptions(t, &fakeProvider{}, nil), spec)); !c.Record {
			t.Errorf("%s starts without --record", spec.Name)
		}
	}
}

func TestEachSessionGetsItsOwnTokenFile(t *testing.T) {
	o := testOptions(t, &fakeProvider{}, nil)
	argvOf(t, o, workerSpec())
	argvOf(t, o, reviewerSpec())
	f := identity.Folder{Home: o.Home}

	for _, name := range []string{"worker-t1", "review-t1-1"} {
		if got, err := f.Authenticate(protocol.Caller{Agent: name, Token: f.Token(name)}); err != nil || got != name {
			t.Errorf("the token of %s names %q, %v", name, got, err)
		}
	}
}

func TestWorkerResumeIssuesANewToken(t *testing.T) {
	workerResumeGrace = 0
	o := testOptions(t, &fakeProvider{resumable: true}, nil)
	argvOf(t, o, workerSpec())
	f := identity.Folder{Home: o.Home}
	old := f.Token("worker-t1")

	err := WithAdapters(&fakeMux{endAfterStart: map[string]bool{}}, o).Start(resumeSpec())
	if err != nil {
		t.Fatalf("Start of the resume: %s", err)
	}

	if _, err := f.Authenticate(protocol.Caller{Agent: "worker-t1", Token: old}); err == nil {
		t.Error("the old token still works")
	}
	if got, err := f.Authenticate(protocol.Caller{Agent: "worker-t1", Token: f.Token("worker-t1")}); err != nil || got != "worker-t1" {
		t.Errorf("the new token names %q, %v", got, err)
	}
}
