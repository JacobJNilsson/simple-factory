// Package arrival holds what sfy and a provider share about whether a text reached a session's model.
package arrival

import (
	"regexp"
	"time"
)

// State is what a provider knows about whether one text reached the model.
type State int

// The states of a text. CannotTell is the zero value, so a provider that sets nothing claims nothing.
const (
	CannotTell State = iota
	NotYet
	Arrived
)

// Sign is a provider's answer about one text.
type Sign struct {
	State State
	// Hold is set only with NotYet, when the text can still arrive without another send.
	Hold bool
	// Why is the reason for the log, and only CannotTell sets it.
	Why string
}

const (
	// Wait is how long sfy waits for the sign of a given text before it sends the text again.
	Wait = 2 * time.Minute
	// MaxSends is how often sfy gives one text in all, so a lost text cannot repeat without end.
	MaxSends = 3
	// Repeat is the first line of a text that sfy sends again.
	Repeat = "sfy sends this text again. Skip it if you already acted on it."
)

// Mark returns the line that ends the text with the given id.
func Mark(id string) string { return "[sfy-id " + id + "]" }

// A line that reads as a mark can hold leading backslashes once it is escaped.
var (
	markLine    = regexp.MustCompile(`(?m)^\[sfy-id ([A-Za-z0-9-]+)\]$`)
	toEscape    = regexp.MustCompile(`(?m)^(\\*\[sfy-id [A-Za-z0-9-]+\])$`)
	escapedLine = regexp.MustCompile(`(?m)^\\(\\*\[sfy-id [A-Za-z0-9-]+\])$`)
)

// MarksIn returns the ids of the lines of text that are marks, in order.
func MarksIn(text string) []string {
	var ids []string
	for _, match := range markLine.FindAllStringSubmatch(text, -1) {
		ids = append(ids, match[1])
	}
	return ids
}

// EscapeMarks puts a backslash before each line of body that reads as a mark, so a body cannot carry the mark of a text.
func EscapeMarks(body string) string { return toEscape.ReplaceAllString(body, `\${1}`) }

// UnescapeMarks returns the body that EscapeMarks got.
func UnescapeMarks(body string) string { return escapedLine.ReplaceAllString(body, `${1}`) }
