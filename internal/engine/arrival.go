package engine

import (
	"fmt"
	"strings"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/store"
)

// gaveUp tells the lead about a text that became lost. For a text to the lead, it tells the operator.
func (e *Engine) gaveUp(t store.Text) {
	report := fmt.Sprintf("sfy gave a %s text to %s %d times and found no sign that it arrived. Its id is %s. Run sfy status for the list.",
		t.Kind, t.To, t.Sends, t.ID)
	if t.Kind == "message" {
		report += fmt.Sprintf(" Its message waits unread in the inbox of %s.", t.To)
	}
	// A report to the lead about a text to the lead could get lost too, and each loss would make another report.
	var err error
	if t.To == protocol.Lead {
		err = e.l.Notify(protocol.Lead, report)
	} else {
		err = e.message(protocol.Lead, "sfy", report)
	}
	if err != nil {
		e.logf("reporting the lost text %s to %s failed: %v", t.ID, t.To, err)
	}
}

// renderLost returns the section of status.md that lists the lost texts, without their bodies. It is empty when no text is lost.
func (e *Engine) renderLost() string {
	lost := e.notes.Lost()
	if len(lost) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n## Texts with no sign of arrival\n\n")
	for _, t := range lost {
		fmt.Fprintf(&b, "- %s: %s %s, %d gives, last at %s\n",
			t.To, t.Kind, t.ID, t.Sends, t.GivenAt.In(time.Local).Format("2006-01-02 15:04 MST"))
	}
	return b.String()
}
