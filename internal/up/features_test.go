package up

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

// answerOnce makes a fake sfy process on the socket of home. It gives ans to the first request.
func answerOnce(t *testing.T, home string, ans protocol.Answer) {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "unix", socket(home))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		// Read the whole request first so the client's write cannot hit a closed socket.
		_, _ = bufio.NewReader(conn).ReadBytes('\n')
		_ = json.NewEncoder(conn).Encode(ans)
	}()
}

func TestFeaturesReportsTheBinaryAndTheRunningProcess(t *testing.T) {
	newProcess, err := json.Marshal(protocol.Build{Release: "0.22.1", Features: []string{"bases"}})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		serves *protocol.Answer
		golden string
	}{
		{"no process runs", nil, "features_no_process.json"},
		{"an old process does not know the request", &protocol.Answer{Error: `unknown command "features"`}, "features_old_process.json"},
		{"a new process reports its release", &protocol.Answer{OK: true, JSON: true, Text: string(newProcess)}, "features_new_process.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home, err := os.MkdirTemp("", "ff")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(home) })
			if tt.serves != nil {
				answerOnce(t, home, *tt.serves)
			}
			var out bytes.Buffer

			err = Features(factoryTestEnv(home, home), &out, "0.23.0")

			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(filepath.Join("testdata", tt.golden))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(out.Bytes(), want) {
				t.Errorf("got:\n%s\nwant:\n%s", out.Bytes(), want)
			}
		})
	}
}
