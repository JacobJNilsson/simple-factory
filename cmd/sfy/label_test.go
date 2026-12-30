package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
)

// labelFactory makes the factory acme in a temporary user home, and returns its folder and an app that runs in it.
func labelFactory(t *testing.T) (home string, a app, out *bytes.Buffer) {
	t.Helper()
	userHome := t.TempDir()
	home = filepath.Join(config.FactoriesDir(userHome), "acme")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "folder"), []byte("/work/acme\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out = &bytes.Buffer{}
	env := func(k string) string { return map[string]string{"HOME": userHome, "SFY_HOME": home}[k] }
	return home, app{getenv: env, stdout: out, stderr: &bytes.Buffer{}}, out
}

func TestLabelPrintsChangesAndBringsBackTheLabel(t *testing.T) {
	// Each step runs on the factory that the steps before it left.
	steps := []struct {
		args          []string
		code          int
		label, stdout string
	}{
		{[]string{"label"}, 0, "", "Factory acme has no label.\n"},
		{[]string{"label", "--undo"}, 1, "", ""},
		{[]string{"label", "Old"}, 0, "Old", `The label of factory acme changed from no label to "Old".` + "\n"},
		{[]string{"label", "New"}, 0, "New", `The label of factory acme changed from "Old" to "New".` + "\n"},
		{[]string{"label", "New"}, 0, "New", "Factory acme is shown as New.\n"},
		{[]string{"label"}, 0, "New", "Factory acme is shown as New.\n"},
		{[]string{"label", "--undo"}, 0, "Old", `The label of factory acme changed from "New" to "Old".` + "\n"},
		{[]string{"label", "--undo"}, 0, "New", `The label of factory acme changed from "Old" to "New".` + "\n"},
		{[]string{"label", "--other"}, 2, "New", ""},
		{[]string{"label", "--"}, 2, "New", ""},
		{[]string{"label", "--clear", "x"}, 2, "New", ""},
		{[]string{"label", "--clear"}, 0, "", `The label of factory acme changed from "New" to no label.` + "\n"},
		{[]string{"label", "--", "-x"}, 0, "-x", `The label of factory acme changed from no label to "-x".` + "\n"},
		{[]string{"label", ""}, 0, "", `The label of factory acme changed from "-x" to no label.` + "\n"},
	}
	home, a, out := labelFactory(t)
	for _, step := range steps {
		out.Reset()

		code := a.run(step.args)

		if code != step.code || out.String() != step.stdout || config.LabelOf(home) != step.label {
			t.Fatalf("sfy %q: code %d, stdout %q, label %q, want %d, %q and %q",
				step.args, code, out.String(), config.LabelOf(home), step.code, step.stdout, step.label)
		}
	}
}
