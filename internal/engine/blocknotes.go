package engine

import (
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/task"
)

// blockNoteFirst is how long a blocked report waits before sfy reminds the lead. blockNoteRepeat is the time between later reminders.
const (
	blockNoteFirst  = 15 * time.Minute
	blockNoteRepeat = 30 * time.Minute
)

// blockNoted records the reminders that sfy sent for one blocked report.
// agent and since tell a new block of the task from the recorded one.
type blockNoted struct {
	agent string
	since time.Time
	sent  int
}

// blockNotesDue returns how many reminders are due for a blocked report that has waited this long.
func blockNotesDue(waited time.Duration) int {
	if waited < blockNoteFirst {
		return 0
	}
	return 1 + int((waited-blockNoteFirst)/blockNoteRepeat)
}

// blockNote builds the reminder for the blocked report b of task t.
// The question comes last, so its own punctuation ends the note.
func blockNote(t task.Task, b task.Block, waited time.Duration) string {
	// Feedback on a task in review ends the reviewer, so it does not answer a reviewer's question.
	answers := fmt.Sprintf("sfy send %s <text> or sfy escalate %s <text>", b.Agent, t.ID)
	if b.Worker {
		answers = fmt.Sprintf("sfy send %s <text>, sfy task feedback %s <text> or sfy escalate %s <text>", b.Agent, t.ID, t.ID)
	}
	return fmt.Sprintf("Task %s has waited %s for an answer to %s. Answer with %s. The question: %s",
		t.ID, minutes(waited), b.Agent, answers, clip(b.Text))
}

// noteBlocks reminds the lead of the open blocked reports that are due, in one message with a line for each task.
// A failed send keeps the recorded counts, so the next tick tries again.
func (e *Engine) noteBlocks() error {
	// The records stay, so a reminder that came due during a pause follows at the first tick after it.
	if _, paused := e.paused(); paused {
		return nil
	}
	tasks, err := e.tickTasks()
	if err != nil {
		return err
	}
	now := e.c.Now()
	var notes []string
	open, due := map[string]blockNoted{}, map[string]blockNoted{}
	for _, t := range tasks {
		b, ok := e.openBlock(t)
		if t.State == task.Escalated || !ok {
			continue
		}
		record := e.blockNoted[t.ID]
		if record.agent != b.Agent || !record.since.Equal(b.Since) {
			record = blockNoted{agent: b.Agent, since: b.Since}
		}
		open[t.ID] = record
		waited := now.Sub(b.Since)
		// sent takes the number of due reminders, so a long stop of sfy gives one note and not one for each missed time.
		if n := blockNotesDue(waited); n > record.sent {
			record.sent = n
			due[t.ID] = record
			notes = append(notes, blockNote(t, b, waited))
		}
	}
	// A task with no open block loses its record here, so an answered block gets no more reminders.
	e.blockNoted = open
	if len(notes) == 0 {
		return nil
	}
	if err := e.message("lead", "sfy", strings.Join(notes, "\n")); err != nil {
		return err
	}
	maps.Copy(e.blockNoted, due)
	return nil
}
