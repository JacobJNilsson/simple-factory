package engine

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/JacobJNilsson/simple-factory/internal/engine/delivery"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

// cancelCommands is the argument of sfy lead command that drops the held commands.
const cancelCommands = "--cancel"

// leadCommand types the operator's slash command into the lead when it waits, and holds it otherwise.
// The argument --cancel drops the held commands instead.
func (e *Engine) leadCommand(req protocol.Request) (string, error) {
	line := strings.TrimSpace(text(req, req.Args))
	if line == cancelCommands {
		return fmt.Sprintf("Dropped %d held commands.", e.notes.CancelCommands(protocol.Lead)), nil
	}
	if err := checkLeadCommand(line, e.l.RefusedCommand); err != nil {
		return "", err
	}
	outcome, err := e.notes.Command(protocol.Lead, line)
	switch outcome {
	case delivery.Held:
		return fmt.Sprintf("The lead does not wait for input now. sfy types %s when it waits.", line), err
	case delivery.Skipped:
		return "", errors.New("no lead runs, so sfy typed nothing")
	}
	return fmt.Sprintf("Typed %s.", line), err
}

// maxLeadText is the most bytes of text that sfy lead type takes. A text that is too long to type goes to the lead as a message.
const maxLeadText = 16 << 10

// leadType types the operator's text into the lead as a user turn at once. It holds the text while a dialog is open or the lead is starting.
// The answer and the log never hold the text, because a web message may be long and private.
func (e *Engine) leadType(req protocol.Request) (string, error) {
	body := text(req, req.Args)
	if err := checkLeadText(body); err != nil {
		return "", err
	}
	outcome, err := e.notes.Text(protocol.Lead, body)
	switch outcome {
	case delivery.Held:
		return "The lead does not wait for input now. sfy types the text when it waits. Reason: " + e.notes.HoldReason(protocol.Lead) + ".", err
	case delivery.TypedIntoTurn:
		return "Typed the text into the running turn. The lead reads it after its current tool call or at the end of the turn.", err
	case delivery.Skipped:
		return "", errors.New("no lead runs, so sfy typed nothing")
	case delivery.TooLong:
		return "The text is too long to type, so sfy sent it to the lead as a message from the operator.", e.message(protocol.Lead, "operator", body)
	}
	return "Typed the text.", err
}

// HandOverTexts sends the texts that sfy holds for the lead as messages from the operator, after one message from sfy that says why.
// The sfy process runs it when it stops, so the held texts reach a lead that runs on while sfy is down. Held slash commands are dropped.
// It also runs it before it takes requests, because sfy types no text that a killed process held.
// It tries every text. The log and the errors never hold a text.
func (e *Engine) HandOverTexts() error {
	e.lock()
	defer e.mu.Unlock()
	return e.handOverTexts("it stopped or restarted")
}

// handOverTexts is HandOverTexts for a caller that holds the lock. when ends the sentence "sfy held the texts when".
func (e *Engine) handOverTexts(when string) error {
	count := e.notes.TextCount(protocol.Lead)
	if count == 0 {
		return nil
	}
	noun, handed := "texts", "They follow as messages"
	if count == 1 {
		noun, handed = "text", "It follows as a message"
	}
	noteErr := e.message(protocol.Lead, "sfy", fmt.Sprintf("sfy held %d %s of the operator when %s. %s from the operator.", count, noun, when, handed))
	var tellErrs []error
	storeErr := e.notes.HandOverTexts(protocol.Lead, func(body string) error {
		if err := e.storeMessage(protocol.Lead, "operator", body); err != nil {
			return err
		}
		// The message is stored, so a failed note must not keep the text held.
		tellErrs = append(tellErrs, e.notes.Message(protocol.Lead, "new message"))
		return nil
	})
	e.logf("handed %d held %s to lead", count-e.notes.TextCount(protocol.Lead), noun)
	return errors.Join(noteErr, storeErr, errors.Join(tellErrs...))
}

// checkLeadText fails for text that the lead's prompt would not take as plain input.
// Other control characters than line feed and tab could carry escape sequences into the pane.
// A text that starts with "/" is the job of sfy lead command.
func checkLeadText(body string) error {
	trimmed := strings.TrimSpace(body)
	switch {
	case trimmed == "":
		return errors.New("sfy lead type needs text")
	case len(body) > maxLeadText:
		return fmt.Errorf("sfy lead type takes at most %d bytes of text", maxLeadText)
	case strings.ContainsFunc(body, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }):
		return errors.New("sfy lead type refuses control characters other than line feed and tab")
	case strings.HasPrefix(trimmed, "/"):
		return errors.New("sfy lead type refuses text that starts with /. Use sfy lead command for a slash command")
	}
	return nil
}

// leadInterrupt presses Escape once in the lead's pane, and only while a hook reports a turn.
// A second Escape at an empty prompt opens Claude Code's rewind menu.
func (e *Engine) leadInterrupt(protocol.Request) (string, error) {
	if e.sess.isGone(protocol.Lead) {
		return "", errors.New("no lead runs, so sfy pressed nothing")
	}
	if !e.notes.RunsTurn(protocol.Lead) {
		return "", errors.New("the lead runs no turn as far as sfy knows, so sfy pressed nothing")
	}
	if err := e.l.Escape(protocol.Lead); err != nil {
		return "", err
	}
	e.notes.Interrupted(protocol.Lead)
	e.logf("pressed Escape in the lead for the operator")
	return "Pressed Escape in the lead.", nil
}

// checkLeadCommand fails unless line is one line of text that starts with "/" and names no command that refused reports.
func checkLeadCommand(line string, refused func(name string) bool) error {
	if !strings.HasPrefix(line, "/") || strings.ContainsFunc(line, unicode.IsControl) {
		return errors.New("sfy lead command needs one line of text that starts with /, such as /effort high")
	}
	name := strings.ToLower(strings.Fields(line)[0])
	if refused(name) {
		return fmt.Errorf("sfy lead command refuses %s, because it ends or replaces the conversation that sfy tracks", name)
	}
	return nil
}
