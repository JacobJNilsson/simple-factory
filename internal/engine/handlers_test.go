package engine

import (
	"maps"
	"slices"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

func TestEveryProtocolCommandHasAHandler(t *testing.T) {
	var want []string
	for _, c := range protocol.Commands {
		want = append(want, c.Name)
	}
	slices.Sort(want)

	got := slices.Sorted(maps.Keys(handlers))

	if !slices.Equal(want, got) {
		t.Fatalf("handler names: got %q, want %q", got, want)
	}
}

func TestEveryEngineKindEqualsItsProtocolKind(t *testing.T) {
	want := []protocol.Kind{protocol.KindOperator, protocol.KindLead, protocol.KindWorker, protocol.KindReviewer}

	got := []protocol.Kind{protocol.Kind(operator), protocol.Kind(lead), protocol.Kind(worker), protocol.Kind(reviewer)}

	if !slices.Equal(want, got) {
		t.Fatalf("engine kinds: got %q, want %q", got, want)
	}
}
