// Package lead holds the lead's session spec, its prompt file and its first messages.
package lead

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/JacobJNilsson/simple-factory/internal/launcher"
	"github.com/JacobJNilsson/simple-factory/internal/prompts"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

// startRules points the lead at the lead-memory part, so a layer that replaces the part also decides what the lead reads at a start.
const startRules = "Follow the start rules of your prompt's memory section."

// FirstMessage is the first message of a new lead conversation. It names the folder, so the lead needs no command to find it.
func FirstMessage(home string) string {
	return "Your factory folder is " + home + ". " + startRules + " Then wait for the operator."
}

// resumeMessage is the first message of a resumed lead. Its conversation already holds the full prompt.
func resumeMessage(home string) string {
	return "sfy started again. Your factory folder is " + home + ". " + startRules
}

// wakeMessage is the first message of a lead that sfy woke for a message.
func wakeMessage(home string) string {
	return "sfy woke you, because a message arrived. Your factory folder is " + home + ". " + startRules + " Then run sfy inbox."
}

// Lead is the lead of one factory.
type Lead struct {
	home, dir string
	layers    []string
	quickList bool
	model     string
	l         launcher.Launcher
}

// New returns the lead of the factory folder home, which works in dir and runs model.
// Its prompt comes from layers, lowest first, and offers the list quick when quickList is true. l starts its session.
func New(home, dir string, layers []string, quickList bool, model string, l launcher.Launcher) Lead {
	return Lead{home: home, dir: dir, layers: layers, quickList: quickList, model: model, l: l}
}

// Spec returns the spec of the lead, with first as the first message of a resumed conversation.
func (ld Lead) Spec(first string) session.Spec {
	return session.Spec{
		Name: protocol.Lead, Kind: protocol.Lead, Dir: ld.dir, Model: ld.model, Prompt: FirstMessage(ld.home),
		ResumePrompt: first,
	}
}

// Start records the prompt and starts the lead. It resumes the last conversation when it can, and reports whether it did.
func (ld Lead) Start() (resumed bool, err error) {
	if _, err := RecordPrompt(ld.home, ld.l.Rules, ld.layers, ld.quickList); err != nil {
		return false, err
	}
	return ld.l.StartLead(ld.Spec(resumeMessage(ld.home)))
}

// Command records the prompt and returns the argv that runs the lead in the caller's terminal, without starting a session.
// resumed reports whether the argv resumes the last conversation.
func (ld Lead) Command() (argv []string, resumed bool, err error) {
	if _, err := RecordPrompt(ld.home, ld.l.Rules, ld.layers, ld.quickList); err != nil {
		return nil, false, err
	}
	return ld.l.LeadCommand(ld.Spec(resumeMessage(ld.home)))
}

// WakeSpec returns the spec of a lead wake. It records the prompt first, as every lead start does.
func (ld Lead) WakeSpec() (session.Spec, error) {
	if _, err := RecordPrompt(ld.home, ld.l.Rules, ld.layers, ld.quickList); err != nil {
		return session.Spec{}, err
	}
	return ld.Spec(wakeMessage(ld.home)), nil
}

// PromptPath is the file that holds the prompt of the running lead.
func PromptPath(home string) string { return filepath.Join(home, "lead-prompt.md") }

// RecordPrompt saves the lead's prompt that a build uses now, and reports whether it differs from the saved one.
// A missing file counts as a change, because the lead may predate the file.
func RecordPrompt(home string, rules prompts.Rules, layers []string, quickList bool) (changed bool, err error) {
	text, err := rules.Lead(layers, quickList)
	if err != nil {
		return false, err
	}
	path := PromptPath(home)
	old, err := os.ReadFile(path)
	if err == nil && string(old) == text {
		return false, nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	return true, os.WriteFile(path, []byte(text), 0o600)
}
