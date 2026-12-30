package protocol_test

import (
	"regexp"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

func TestFeaturesAreValidAndUnique(t *testing.T) {
	valid := regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	seen := map[string]bool{}
	for _, name := range protocol.Features() {
		if !valid.MatchString(name) {
			t.Errorf("feature %q is no lower case words joined by -", name)
		}
		if seen[name] {
			t.Errorf("feature %q occurs twice", name)
		}
		seen[name] = true
	}
	for _, name := range []string{"task-claim", "up-with"} {
		if !seen[name] {
			t.Errorf("the features lack %s", name)
		}
	}
}
