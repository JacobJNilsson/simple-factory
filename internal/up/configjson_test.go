package up

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
)

func TestShowConfigJSONPrintsEachKindOfSettingWithItsSource(t *testing.T) {
	env, userHome, home := configFactory(t)
	writeTestFile(t, filepath.Join(config.DefaultHome(userHome), "config.toml"), "max_workers = 3\n")
	writeTestFile(t, filepath.Join(home, "config.toml"), "review_rounds = 4\nmultiplexer = \"tmux\"\n[session_settings.worker.env]\nTOKEN = \"secret\"\n")
	var out bytes.Buffer

	if err := ShowConfigJSON(env, &out, io.Discard); err != nil {
		t.Fatal(err)
	}

	got := strings.NewReplacer(userHome, "<home>").Replace(out.String())
	want, err := os.ReadFile(filepath.Join("testdata", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("output:\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(out.String(), "secret") {
		t.Errorf("output holds a secret:\n%s", out.String())
	}
}

func TestShowConfigJSONNamesTheSameKeysAndSourcesAsTheText(t *testing.T) {
	env, userHome, home := configFactory(t)
	writeTestFile(t, filepath.Join(config.DefaultHome(userHome), "config.toml"), "max_workers = 3\n")
	writeTestFile(t, filepath.Join(home, "config.toml"), "review_rounds = 4\n[session_settings.worker.env]\nTOKEN = \"secret\"\n")
	var doc struct {
		Settings map[string]struct{ Source string }
	}
	var out bytes.Buffer
	if err := ShowConfigJSON(env, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	line := regexp.MustCompile(`(?m)^(\S+) = .* # (.*)$`)
	text := map[string]string{}
	for _, m := range line.FindAllStringSubmatch(showConfig(t, env), -1) {
		text[m[1]] = m[2]
	}

	if len(text) != len(doc.Settings) {
		t.Errorf("text has %d settings, JSON has %d", len(text), len(doc.Settings))
	}
	for key, source := range text {
		if got := doc.Settings[key].Source; got != source {
			t.Errorf("%s: JSON source %q, text source %q", key, got, source)
		}
	}
}

func TestShowConfigJSONPrintsNothingForAConfigThatDoesNotLoad(t *testing.T) {
	env, _, home := configFactory(t)
	writeTestFile(t, filepath.Join(home, "config.toml"), "max_workers = \n")
	var out bytes.Buffer

	err := ShowConfigJSON(env, &out, io.Discard)

	if err == nil || out.Len() != 0 {
		t.Errorf("got error %v and output %q, want an error and no output", err, out.String())
	}
}
