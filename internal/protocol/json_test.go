package protocol_test

import (
	"bytes"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

func TestWriteJSONIndentsByTwoSpacesAndKeepsHTMLCharacters(t *testing.T) {
	var b bytes.Buffer
	err := protocol.WriteJSON(&b, map[string][]string{"a": {"<b>&"}})
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"a\": [\n    \"<b>&\"\n  ]\n}\n"
	if got := b.String(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
