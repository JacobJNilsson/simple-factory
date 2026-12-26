package starthook_test

import (
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/engine"
	"github.com/JacobJNilsson/simple-factory/internal/starthook"
)

func TestOnlyAWaitAnswerHoldsTheTaskBack(t *testing.T) {
	question := `{"version":1,"event":"start","factory":"web","home":"/factories/web","task":"t7","repo":"/repos/web","machine":{"active":5,"max":9}}`
	tests := []struct {
		name, command string
		timeout       time.Duration
		start, failed bool
	}{
		{name: "wait after the question on stdin", command: `test "$(cat)" = '` + question + `' && echo wait; echo start`, timeout: time.Minute},
		{name: "start", command: "echo start", timeout: time.Minute, start: true},
		{name: "another answer", command: "echo later", timeout: time.Minute, start: true, failed: true},
		{name: "a failed exit", command: "echo wait; exit 1", timeout: time.Minute, start: true, failed: true},
		{name: "past the deadline", command: "echo wait; sleep 60", timeout: 200 * time.Millisecond, start: true, failed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			hook := starthook.Hook{Command: tt.command, Factory: "web", Home: "/factories/web"}

			start, err := hook.Ask(engine.StartQuestion{Task: "t7", Repo: "/repos/web", Active: 5, Max: 9}, time.Now().Add(tt.timeout))

			if start != tt.start || (err != nil) != tt.failed {
				t.Fatalf("Ask = %t, %v, want %t and an error: %t", start, err, tt.start, tt.failed)
			}
		})
	}
}
