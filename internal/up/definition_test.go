package up

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/process"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

// recordDefinition writes definition.toml as a start of the sfy process with the rig's config and prompt files does.
func recordDefinition(t *testing.T, r *rig) {
	t.Helper()
	d, err := buildDefinition(r.o.config, r.o.proc, r.o.layers)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeDefinition(r.o.home, d); err != nil {
		t.Fatal(err)
	}
}

func TestRestartReportsAChangedKeyAndTellsTheLead(t *testing.T) {
	r := runningRig(t)
	recordDefinition(t, r)
	r.o.config.Models.Worker = "opus"

	if err := restart(r.o); err != nil {
		t.Fatal(err)
	}

	line := `Setting models.worker changed from "" to "opus".`
	if !strings.HasPrefix(r.out.String(), line+"\nStopped the sfy process.\n") {
		t.Errorf("output %q, want it to start with %q", r.out.String(), line)
	}
	if want := []protocol.Request{noteRequest("sfy restarted.\n" + line)}; !reflect.DeepEqual(r.calls, want) {
		t.Errorf("requests %+v, want %+v", r.calls, want)
	}
}

func TestRestartReportsARemovedPromptFile(t *testing.T) {
	r := runningRig(t)
	addition := filepath.Join(r.o.home, "prompts", "worker.d", "writing.md")
	writeTestFile(t, addition, "Write short sentences.\n")
	recordDefinition(t, r)
	if err := os.Remove(addition); err != nil {
		t.Fatal(err)
	}

	if err := restart(r.o); err != nil {
		t.Fatal(err)
	}

	line := "The worker prompt file worker.d/writing.md was removed."
	if !strings.HasPrefix(r.out.String(), line+"\n") {
		t.Errorf("output %q, want it to start with %q", r.out.String(), line)
	}
}

func TestRestartReportsAChangedPromptFile(t *testing.T) {
	r := runningRig(t)
	addition := filepath.Join(r.o.home, "prompts", "reviewer.d", "a.md")
	writeTestFile(t, addition, "one\n")
	recordDefinition(t, r)
	writeTestFile(t, addition, "two\n")
	writeTestFile(t, filepath.Join(r.o.home, "prompts", "reviewer.md"), "base\n")

	if err := restart(r.o); err != nil {
		t.Fatal(err)
	}

	want := "The reviewer prompt file reviewer.d/a.md was changed.\nThe reviewer prompt file reviewer.md was added.\n"
	if !strings.HasPrefix(r.out.String(), want) {
		t.Errorf("output %q, want it to start with %q", r.out.String(), want)
	}
}

func TestDefinitionReportNamesAPromptFileThatABaseGains(t *testing.T) {
	userHome, home := t.TempDir(), t.TempDir()
	base := filepath.Join(userHome, "base")
	writeTestFile(t, filepath.Join(base, "config.toml"), "")
	writeTestFile(t, filepath.Join(home, config.BasesFile), base+"\n")
	layers, err := config.Layers(home, userHome)
	if err != nil {
		t.Fatal(err)
	}
	d, err := buildDefinition(config.Config{}, process.Process{}, layers)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeDefinition(home, d); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(base, "prompts", "worker.d", "a.md"), "one\n")

	got, err := definitionReport(home, config.Config{}, process.Process{}, layers)

	if want := []string{"The worker prompt file worker.d/a.md was added."}; err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("report %q, %v, want %q", got, err, want)
	}
}

func TestDefinitionListsAgentPermissions(t *testing.T) {
	// The agent push copies the worker's lists and sets none, and the agent fix sets its own.
	p, err := process.Parse("claude", process.SessionHarnesses(), `
[agents.worker.permissions]
allow = ["Bash(gh pr view *)"]

[agents.fix]
like = "worker"
permissions = { excluded_commands = ["gh *"] }
`)
	if err != nil {
		t.Fatal(err)
	}

	d, err := buildDefinition(config.Config{}, p, nil)
	if err != nil {
		t.Fatal(err)
	}

	got := map[string]string{}
	for key, value := range d.Settings {
		if strings.HasPrefix(key, "agents.") {
			got[key] = value
		}
	}
	want := map[string]string{
		"agents.worker.permissions.allow":          `["Bash(gh pr view *)"]`,
		"agents.fix.permissions.excluded_commands": `["gh *"]`,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("agent settings %q, want %q", got, want)
	}
}

func TestRestartSaysSoInOneLineWhenNothingChanged(t *testing.T) {
	r := runningRig(t)
	recordDefinition(t, r)

	if err := restart(r.o); err != nil {
		t.Fatal(err)
	}

	want := protocol.NoDefinitionChange + "\nStopped the sfy process.\nStarted the sfy process.\nTold the lead.\n"
	if r.out.String() != want {
		t.Errorf("output %q, want %q", r.out.String(), want)
	}
	if want := []protocol.Request{noteRequest("sfy restarted.\n" + protocol.NoDefinitionChange)}; !reflect.DeepEqual(r.calls, want) {
		t.Errorf("requests %+v, want %+v", r.calls, want)
	}
}

func TestRestartReportsNothingOnAFirstStart(t *testing.T) {
	r := runningRig(t)

	if err := restart(r.o); err != nil {
		t.Fatal(err)
	}

	if want := "Stopped the sfy process.\nStarted the sfy process.\nTold the lead.\n"; r.out.String() != want {
		t.Errorf("output %q, want %q", r.out.String(), want)
	}
}

func TestRestartWarnsAndGoesOnWhenTheDefinitionFileIsBroken(t *testing.T) {
	r := runningRig(t)
	writeTestFile(t, filepath.Join(r.o.home, definitionName), "settings = \n")

	if err := restart(r.o); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(r.err.String(), "no definition report") || !strings.HasPrefix(r.out.String(), "Stopped the sfy process.\n") {
		t.Errorf("warnings %q, output %q", r.err.String(), r.out.String())
	}
}

func TestTheStartOfTheSfyProcessWritesTheDefinition(t *testing.T) {
	// A short folder keeps the socket path within the system limit.
	home, err := os.MkdirTemp("", "fd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	userHome := t.TempDir()
	writeTestFile(t, filepath.Join(home, "config.toml"), "max_workers = 3\n[agents.worker.permissions]\nallow = [\"Bash(gh pr view *)\"]\n")
	writeTestFile(t, filepath.Join(home, "prompts", "worker.d", "writing.md"), "Write short sentences.\n")
	env := func(k string) string { return map[string]string{"HOME": userHome, "SFY_HOME": home}[k] }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, env, io.Discard, "") }()
	waitAnswering(t, socket(home))
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(filepath.Join(home, definitionName))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", info.Mode().Perm())
	}
	// The options of sfy restart must give the same definition as the start did.
	o, err := newOptions(nil, env, io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	got, err := definitionReport(home, o.config, o.proc, o.layers)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{protocol.NoDefinitionChange}; !reflect.DeepEqual(got, want) {
		t.Errorf("report %q, want %q", got, want)
	}
}

func TestTheSfyProcessGetsTheNamesOfPassEnv(t *testing.T) {
	home := t.TempDir()
	userHome := t.TempDir()
	writeTestFile(t, filepath.Join(home, "config.toml"), "pass_env = [\"GOCACHE\"]\n")
	env := func(k string) string { return map[string]string{"HOME": userHome, "SFY_HOME": home}[k] }
	o, err := newOptions([]string{"GOCACHE=/cache"}, env, io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	// The login shell of the machine would add its PATH.
	o.loginPath = nil

	got := o.serveEnviron()

	if !slices.Contains(got, "GOCACHE=/cache") {
		t.Errorf("serveEnviron() = %q, want GOCACHE=/cache in it", got)
	}
}

func TestWriteDefinitionHidesEnvValuesWithMode0600(t *testing.T) {
	home := t.TempDir()
	cfg := config.Config{SessionSettings: map[string]map[string]any{"worker": {"env": map[string]any{"TOKEN": "secret"}}}}
	d, err := buildDefinition(cfg, process.Process{}, []string{home})
	if err != nil {
		t.Fatal(err)
	}

	if err := writeDefinition(home, d); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(home, definitionName)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 || strings.Contains(string(b), "secret") || !strings.Contains(string(b), hiddenValue) {
		t.Errorf("mode %v, file:\n%s", info.Mode().Perm(), b)
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("the folder holds %v, want only %s", entries, definitionName)
	}
}
