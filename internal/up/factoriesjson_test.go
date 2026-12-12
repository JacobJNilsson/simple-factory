package up

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFactoriesJSONListsEveryFactory(t *testing.T) {
	userHome := t.TempDir()
	elsewhere := filepath.Join(t.TempDir(), "other")
	writeTestFile(t, filepath.Join(elsewhere, "notes.md"), "x\n")
	dir := filepath.Join(userHome, ".sfy", "factories")
	writeTestFile(t, filepath.Join(userHome, ".sfy", "config.toml"), "\n")
	writeTestFile(t, filepath.Join(dir, "web", "folder"), "/work/web\n")
	writeTestFile(t, filepath.Join(dir, "web", "label"), "Customer work\n")
	writeTestFile(t, filepath.Join(dir, "web", "name-prefix"), "acme-\n")
	writeTestFile(t, filepath.Join(dir, "bare", "notes.md"), "no folder file\n")
	if err := os.Symlink(filepath.Join(dir, "web"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer

	err := FactoriesJSON(factoryTestEnv(userHome, elsewhere), &out)

	if err != nil {
		t.Fatal(err)
	}
	got := strings.NewReplacer(elsewhere, "<elsewhere>", userHome, "<home>").Replace(out.String())
	want, err := os.ReadFile(filepath.Join("testdata", "factories.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("output:\n%s\nwant:\n%s", got, want)
	}
}

func TestFactoriesJSONHoldsAnEmptyListWithoutFactories(t *testing.T) {
	var out bytes.Buffer

	err := FactoriesJSON(factoryTestEnv(t.TempDir(), ""), &out)

	if err != nil {
		t.Fatal(err)
	}
	if want := "{\n  \"version\": 1,\n  \"factories\": []\n}\n"; out.String() != want {
		t.Errorf("output %q, want %q", out.String(), want)
	}
}
