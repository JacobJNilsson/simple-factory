package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

func printedUsage() string {
	var b bytes.Buffer
	PrintUsage(&b)
	return b.String()
}

func TestUsageNamesEveryFlag(t *testing.T) {
	text := printedUsage()
	for _, line := range []string{
		"sfy up [--headless] [--new-factory]",
		"sfy restart [--update] [--headless]",
		"sfy task new [--factory <factory>] <file|->",
		"sfy task list [--archived]",
		"sfy task archive <id>|--done",
		"sfy label [<text>]",
		"sfy factories",
	} {
		if !strings.Contains(text, line) {
			t.Errorf("the usage lacks %q", line)
		}
	}
}

// usageLine returns the usage line of the command name, which starts with "sfy" and the name.
func usageLine(text, name string) (string, bool) {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "sfy "+name || strings.HasPrefix(line, "sfy "+name+" ") {
			return line, true
		}
	}
	return "", false
}

func TestUsageListsEveryFormFlag(t *testing.T) {
	text := printedUsage()
	for _, c := range protocol.Commands {
		if c.Form == nil {
			continue
		}
		want := c.Form.Flags
		if c.Form.Option != "" {
			want = append(want, c.Form.Option)
		}
		if len(want) == 0 {
			continue
		}
		line, ok := usageLine(text, c.Name)
		if !ok {
			t.Errorf("the usage has no line for %q", c.Name)
			continue
		}
		for _, flag := range want {
			if !strings.Contains(line, "["+flag) {
				t.Errorf("the usage line %q lacks [%s", line, flag)
			}
		}
	}
}

func TestUsagePointsAtTheSettingsAndTheDocs(t *testing.T) {
	text := printedUsage()
	for _, want := range []string{"headless = true", "sfy config", "docs/configuration.md", "SFY_HOME", "SFY_NAME_PREFIX"} {
		if !strings.Contains(text, want) {
			t.Errorf("the usage lacks %q", want)
		}
	}
}

func TestUsageSaysAWrapperReachesAnotherFactory(t *testing.T) {
	want := "It reaches its own factory, not the one of plain sfy."
	if !strings.Contains(printedUsage(), want) {
		t.Errorf("the usage lacks %q", want)
	}
}
