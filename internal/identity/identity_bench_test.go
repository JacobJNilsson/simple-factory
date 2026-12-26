package identity

import (
	"fmt"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

// BenchmarkAuthenticate checks one request of a named session in a factory with many session folders.
func BenchmarkAuthenticate(b *testing.B) {
	f := Folder{Home: b.TempDir()}
	for i := range 2834 {
		if _, err := f.Issue(fmt.Sprintf("worker-t%d", i)); err != nil {
			b.Fatal(err)
		}
	}
	caller := protocol.Caller{Agent: "worker-t1417", Token: f.Token("worker-t1417")}

	for b.Loop() {
		if _, err := f.Authenticate(caller); err != nil {
			b.Fatal(err)
		}
	}
}
