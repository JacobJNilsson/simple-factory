package cli

import (
	"bytes"
	"slices"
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
		"sfy task list [--archived] [--json]",
		"sfy task archive <id>|--done",
		"sfy label [<text>]",
		"sfy factories [--json]",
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
		want := slices.Clone(c.Form.Flags)
		if c.Form.JSON {
			want = append(want, "--json")
		}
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

// cliOnly holds the names in the usage that name no socket command. The empty name is bare sfy.
var cliOnly = []string{"", "up", "register", "hooks", "config", "label", "factories", "features", "help", "lead status", "restart", "hook", "pause", "resume"}

func knownName(name string) bool {
	_, socket := protocol.Lookup(name)
	return socket || slices.Contains(cliOnly, name)
}

// usageNames returns the command names of a usage line, such as both verdicts for "  sfy verdict pass|fail <text...|->".
// Two or more spaces start the line's description, which names no command.
func usageNames(line string) []string {
	command, _, _ := strings.Cut(strings.TrimPrefix(line, "  "), "  ")
	words := strings.Fields(command)[1:]
	argument := slices.IndexFunc(words, func(word string) bool { return strings.ContainsAny(word[:1], "[<-") })
	if argument >= 0 {
		words = words[:argument]
	}
	if len(words) == 0 {
		return []string{""}
	}
	if len(words) == 1 {
		return words
	}
	if strings.Contains(words[1], "|") {
		var names []string
		for _, second := range strings.Split(words[1], "|") {
			names = append(names, words[0]+" "+second)
		}
		return names
	}
	if two := words[0] + " " + words[1]; knownName(two) {
		return []string{two}
	}
	return words[:1]
}

func TestUsageHasALineForEveryCommandForm(t *testing.T) {
	commandBlock, _, _ := strings.Cut(printedUsage(), "\n\n")
	named := map[string]bool{}
	for _, line := range strings.Split(commandBlock, "\n") {
		// A line with more spaces continues the description of the line above.
		if !strings.HasPrefix(line, "  sfy") {
			continue
		}
		for _, name := range usageNames(line) {
			if !knownName(name) {
				t.Errorf("the usage line %q names %q, which is no command", line, name)
			}
			named[name] = true
		}
	}
	for _, c := range protocol.Commands {
		if c.Form != nil && !named[c.Name] {
			t.Errorf("the usage has no line for %q", c.Name)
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

func TestUsageSaysWhichFactoryPlainSfyTakes(t *testing.T) {
	want := "Without it, sfy takes the folder's factory without a name prefix, or else its only factory."
	if !strings.Contains(printedUsage(), want) {
		t.Errorf("the usage lacks %q", want)
	}
}
