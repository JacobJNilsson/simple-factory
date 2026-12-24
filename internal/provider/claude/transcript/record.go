// Package transcript reads a Claude Code transcript and finds the marks in records that the model got.
package transcript

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/JacobJNilsson/simple-factory/internal/arrival"
)

// class is what a transcript record says about the marks in it.
type class int

const (
	// ignored is a record that says nothing about a text, whatever marks it quotes.
	ignored class = iota
	// given is a record that the model got.
	given
	// queued is a text that waits in Claude Code's queue.
	queued
	// dequeued is a text that left the queue, which does not say that the model got it.
	dequeued
	// unknown is a record of a type that this package does not know, with a mark in it.
	unknown
	// broken is a line that is no record.
	broken
)

// record is one line of a transcript.
type record struct {
	class class
	// marks holds the ids of the marks, and is empty for an ignored or a broken record.
	marks []string
	// oldest is set for a dequeue record, which names no text and takes the oldest one from the queue.
	oldest bool
}

// transcriptLine holds the fields of a transcript line that can say something about a text.
type transcriptLine struct {
	Type             string          `json:"type"`
	IsSidechain      bool            `json:"isSidechain"`
	IsCompactSummary bool            `json:"isCompactSummary"`
	Operation        string          `json:"operation"`
	Content          json.RawMessage `json:"content"`
	Message          struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Attachment struct {
		Type      string          `json:"type"`
		Prompt    json.RawMessage `json:"prompt"`
		Envelopes []string        `json:"envelopes"`
	} `json:"attachment"`
}

// classify reads one line of a transcript.
func classify(line []byte) record {
	var l transcriptLine
	// Unmarshal checks the syntax first, so only a JSON object can fill Type.
	// A field of another shape stays empty, and the other fields still decode.
	if err := json.Unmarshal(line, &l); err != nil && l.Type == "" {
		return record{class: broken}
	}
	if l.IsSidechain {
		return record{class: ignored}
	}
	switch l.Type {
	case "user":
		return l.user()
	case "attachment":
		return l.attachment()
	case "queue-operation":
		return l.queueOperation()
	case "assistant", "system", "summary", "file-history-snapshot", "progress",
		"last-prompt", "call-started", "api-request-blob", "api-request", "ai-title":
	default:
		// A newer Claude Code can give a text in a type of its own, so a mark anywhere in it counts.
		if found := marked(unknown, everyString(line)); len(found.marks) > 0 {
			return found
		}
	}
	return record{class: ignored}
}

func (l *transcriptLine) user() record {
	// A compact summary quotes the marks of old texts.
	if l.IsCompactSummary {
		return record{class: ignored}
	}
	return marked(given, contentText(l.Message.Content))
}

var fromTag = regexp.MustCompile(`<.*`)

func (l *transcriptLine) attachment() record {
	switch l.Attachment.Type {
	case "queued_command":
		return marked(given, contentText(l.Attachment.Prompt))
	case "poll_events":
		// A closing tag can follow a mark on its line, so each line ends at its first tag.
		return marked(given, fromTag.ReplaceAllString(strings.Join(l.Attachment.Envelopes, "\n"), ""))
	}
	return record{class: ignored}
}

func (l *transcriptLine) queueOperation() record {
	switch l.Operation {
	case "enqueue":
		return marked(queued, contentText(l.Content))
	case "remove":
		return marked(dequeued, contentText(l.Content))
	case "dequeue":
		return record{class: dequeued, oldest: true}
	}
	return record{class: ignored}
}

func marked(c class, text string) record { return record{class: c, marks: arrival.MarksIn(text)} }

// contentText returns the text of a content field, which is a string or a list of blocks.
// The text of a tool result is what the model got of the tool's output.
func contentText(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return text
	}
	var blocks []struct {
		Type    string          `json:"type"`
		Text    string          `json:"text"`
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(content, &blocks) != nil {
		return ""
	}
	var texts []string
	for _, block := range blocks {
		switch block.Type {
		case "text":
			texts = append(texts, block.Text)
		case "tool_result":
			texts = append(texts, contentText(block.Content))
		}
	}
	return strings.Join(texts, "\n")
}

// everyString returns each string of a JSON line, keys included, on lines of their own.
func everyString(line []byte) string {
	var texts []string
	decoder := json.NewDecoder(bytes.NewReader(line))
	for {
		token, err := decoder.Token()
		if err != nil {
			return strings.Join(texts, "\n")
		}
		if text, ok := token.(string); ok {
			texts = append(texts, text)
		}
	}
}
