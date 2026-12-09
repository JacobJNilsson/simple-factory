package protocol_test

import (
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

func TestEveryFormCountsTheWordsOfItsCommandName(t *testing.T) {
	for _, c := range protocol.Commands {
		if c.Form == nil {
			continue
		}
		if got, want := c.Form.Words, len(strings.Fields(c.Name)); got != want {
			t.Errorf("%q has %d words in its form, want %d", c.Name, got, want)
		}
	}
}

func TestNoCommandNameRepeats(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range protocol.Commands {
		if seen[c.Name] {
			t.Errorf("%q is in the table twice", c.Name)
		}
		seen[c.Name] = true
	}
}
