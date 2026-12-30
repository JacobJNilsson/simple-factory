package engine_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

func TestATextThatSfyCannotStoreGoesToTheLeadAtTheNextTickBeforeNewerTexts(t *testing.T) {
	v := newEnv(t)
	st := &refusingStore{Store: v.st, err: errors.New("disk full")}
	v.restart(st)
	v.e.TellLead("older")
	err := v.e.Tick()
	if !errors.Is(err, st.err) {
		t.Fatalf("Tick: got %v, want %v", err, st.err)
	}
	st.err = nil
	v.e.TellLead("newer")

	v.tick(t)

	var got []string
	for _, m := range v.inbox(t, protocol.Lead) {
		got = append(got, m.Body)
	}
	want := []string{"older", "newer"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
