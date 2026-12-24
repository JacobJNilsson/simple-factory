package transcript

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fixtureLine returns line n of a file in testdata, counted from 1.
func fixtureLine(t *testing.T, file string, n int) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", file))
	if err != nil {
		t.Fatalf("ReadFile: %s", err)
	}
	return strings.Split(string(b), "\n")[n-1]
}

func TestClassify(t *testing.T) {
	type row struct {
		name  string
		line  string
		class class
		marks []string
	}
	// The fixture marks differ only in their last digits.
	const id = "0000000000000000001-0000"
	tests := []row{
		{name: "typed prompt", line: fixtureLine(t, "typed-idle.jsonl", 1), class: given, marks: []string{id + "01"}},
		{name: "typed text enters the queue", line: fixtureLine(t, "typed-rewake-mid-turn.jsonl", 21), class: queued, marks: []string{id + "12"}},
		{name: "queued typed text reaches a running turn", line: fixtureLine(t, "typed-rewake-mid-turn.jsonl", 34), class: given, marks: []string{id + "12"}},
		{name: "queued hook output is removed", line: fixtureLine(t, "typed-rewake-mid-turn.jsonl", 31), class: dequeued, marks: []string{id + "13"}},
		{name: "hook output enters the queue of an idle session", line: fixtureLine(t, "rewake-idle.jsonl", 1), class: queued, marks: []string{id + "04"}},
		{name: "dequeue names no text", line: fixtureLine(t, "rewake-idle.jsonl", 2), class: dequeued},
		{name: "hook output into an idle session", line: fixtureLine(t, "rewake-idle.jsonl", 3), class: given, marks: []string{id + "04"}},
		{name: "stop hook feedback", line: fixtureLine(t, "typed-rewake-stop-busy.jsonl", 19), class: given, marks: []string{id + "05"}},
		{name: "stop hook summary", line: fixtureLine(t, "typed-rewake-stop-busy.jsonl", 20), class: ignored},
		{name: "poll event with a closing tag after the mark", line: fixtureLine(t, "tool-result.jsonl", 19), class: given, marks: []string{id + "06"}},
		{name: "prompt that quotes a mark inside a line", line: fixtureLine(t, "tool-result.jsonl", 1), class: given},
		{name: "poll event without the output that holds the mark", line: fixtureLine(t, "tool-long-output.jsonl", 9), class: given},
		{name: "text enters the queue before Escape", line: fixtureLine(t, "escape-queued.jsonl", 7), class: queued, marks: []string{id + "08"}},
		{name: "queued text after Escape", line: fixtureLine(t, "escape-queued.jsonl", 12), class: given, marks: []string{id + "08"}},
		{name: "subagent prompt", line: fixtureLine(t, "subagent-side.jsonl", 1), class: ignored},
		{name: "tool result of a subagent start", line: fixtureLine(t, "subagent-main.jsonl", 6), class: given},
		{name: "tool result with string content", line: `{"type":"user","message":{"content":[{"type":"tool_result","content":"a\n[sfy-id 1]"}]}}`, class: given, marks: []string{"1"}},
		{name: "tool result with text blocks", line: `{"type":"user","message":{"content":[{"type":"tool_result","content":[{"type":"text","text":"[sfy-id 1]"}]}]}}`, class: given, marks: []string{"1"}},
		{name: "mark only in the full output of a tool", line: `{"type":"user","message":{"content":"a preview"},"toolUseResult":"[sfy-id 1]"}`, class: given},
		{name: "mark inside a line of a poll event", line: `{"type":"attachment","attachment":{"type":"poll_events","envelopes":["<result>[sfy-id 1]</result>"]}}`, class: given},
		{name: "mark in a sidechain record", line: `{"type":"user","isSidechain":true,"message":{"content":"[sfy-id 1]"}}`, class: ignored},
		{name: "compact summary", line: fixtureLine(t, "resume-compact.jsonl", 19), class: ignored},
		{name: "unknown type with a mark", line: `{"type":"queued_input","items":[{"body":"a\n[sfy-id 1]"}]}`, class: unknown, marks: []string{"1"}},
		{name: "unknown type without a mark", line: `{"type":"queued_input","items":[]}`, class: ignored},
		{name: "plain text", line: "[sfy-id 1]", class: broken},
		{name: "JSON list", line: `["[sfy-id 1]"]`, class: broken},
		{name: "half a record", line: `{"type":"user","message":`, class: broken},
	}
	// These types repeat texts that the model already has, or never got.
	for _, typ := range []string{
		"assistant", "system", "summary", "file-history-snapshot", "progress",
		"last-prompt", "call-started", "api-request-blob", "api-request", "ai-title",
	} {
		line := `{"type":"` + typ + `","content":"[sfy-id 1]","message":{"content":"[sfy-id 1]"}}`
		tests = append(tests, row{name: typ + " record that quotes a mark", line: line, class: ignored})
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := classify([]byte(tc.line))

			if got.class != tc.class || !slices.Equal(got.marks, tc.marks) {
				t.Fatalf("classify = class %d, marks %q, want class %d, marks %q", got.class, got.marks, tc.class, tc.marks)
			}
		})
	}
}
