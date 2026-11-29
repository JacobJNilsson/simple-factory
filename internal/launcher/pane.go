package launcher

import (
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/JacobJNilsson/simple-factory/internal/mux"
)

// The pane text keeps at most paneLines lines and paneBytes bytes.
// That is about one screen, which holds the end of a dialog or an error, and keeps the output of sfy up short.
const (
	paneLines = 20
	paneBytes = 2048
)

// leadPane collects the text of a starting lead's terminal for a *LeadStartError.
// text holds the last capture that was not blank. noTemplate records that the set has no capture template.
type leadPane struct {
	m          mux.Mux
	name       string
	text       string
	noTemplate bool
}

// read captures the terminal once. A failed or blank capture keeps the text of an earlier capture.
func (p *leadPane) read() {
	raw, err := p.m.Capture(p.name)
	if errors.Is(err, mux.ErrNoCapture) {
		p.noTemplate = true
		return
	}
	if err != nil {
		return
	}
	if text := paneText(raw); text != "" {
		p.text = text
	}
}

// fill sets the Pane of failed, or its PaneNote when no capture had text.
func (p *leadPane) fill(failed *LeadStartError) {
	failed.Pane = p.text
	switch {
	case p.text != "":
	case p.noTemplate:
		failed.PaneNote = "the template set has no capture template"
	default:
		failed.PaneNote = "sfy could not read the lead's terminal before it closed"
	}
}

// escapeSequence matches a terminal escape sequence: a CSI sequence, an OSC sequence, or an escape with one more character.
var escapeSequence = regexp.MustCompile(`\x1b(\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)?|[@-_])`)

// paneText returns the last lines of raw that are not blank, without escape sequences and control characters.
// It keeps at most paneLines lines and the last paneBytes bytes, cut at the start of a character.
func paneText(raw string) string {
	plain := strings.Map(printable, strings.ToValidUTF8(escapeSequence.ReplaceAllString(raw, ""), ""))
	var lines []string
	for _, line := range strings.Split(plain, "\n") {
		if line = strings.TrimRight(line, " "); strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	text := strings.Join(lines[max(0, len(lines)-paneLines):], "\n")
	if len(text) <= paneBytes {
		return text
	}
	text = text[len(text)-paneBytes:]
	for text != "" && !utf8.RuneStart(text[0]) {
		text = text[1:]
	}
	return text
}

// printable keeps a line break, turns a tab into a space and drops every other control character.
func printable(r rune) rune {
	switch {
	case r == '\n':
		return r
	case r == '\t':
		return ' '
	case unicode.IsControl(r):
		return -1
	}
	return r
}
