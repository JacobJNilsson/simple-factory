package engine

import (
	"errors"
	"sync"

	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

// leadTexts holds the texts of TellLead that wait for the next tick. It has its own lock, apart from the engine's.
type leadTexts struct {
	mu    sync.Mutex
	texts []string
}

// TellLead sends the lead a message from sfy at the next tick. A caller may hold the engine's lock, as a session start can.
func (e *Engine) TellLead(text string) {
	e.toLead.mu.Lock()
	defer e.toLead.mu.Unlock()
	e.toLead.texts = append(e.toLead.texts, text)
}

func (e *Engine) sendLeadTexts() error {
	e.toLead.mu.Lock()
	texts := e.toLead.texts
	e.toLead.texts = nil
	e.toLead.mu.Unlock()
	var errs []error
	for i, text := range texts {
		if err := e.storeMessage(protocol.Lead, "sfy", text); err != nil {
			e.toLead.mu.Lock()
			e.toLead.texts = append(texts[i:], e.toLead.texts...)
			e.toLead.mu.Unlock()
			return errors.Join(append(errs, err)...)
		}
		// A stored message waits in the lead's inbox, so a failed note must not store it again.
		errs = append(errs, e.notes.Message(protocol.Lead, "new message"))
	}
	return errors.Join(errs...)
}
