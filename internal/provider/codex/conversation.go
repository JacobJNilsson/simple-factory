package codex

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/JacobJNilsson/simple-factory/internal/session"
)

// The files in a session's folder that the SessionStart hook writes.
const (
	conversationFile = "conversation-id"
	readyFile        = "hooks-ready"
)

var conversationID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// RecordStart records that the SessionStart hook of the session of name ran, and the id of its conversation.
// home is the factory folder.
func RecordStart(home, name, id string) error {
	if !conversationID.MatchString(id) {
		return fmt.Errorf("codex: %q is no conversation id", id)
	}
	folder := filepath.Join(home, "sessions", name)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return fmt.Errorf("codex: %w", err)
	}
	// The id goes first, so a session that counts as ready has it.
	if err := os.WriteFile(filepath.Join(folder, conversationFile), []byte(id+"\n"), 0o600); err != nil {
		return fmt.Errorf("codex: %w", err)
	}
	if err := os.WriteFile(filepath.Join(folder, readyFile), nil, 0o600); err != nil {
		return fmt.Errorf("codex: %w", err)
	}
	return nil
}

// recorded returns the recorded conversation id of the named session, or false when the session has none.
func (a adapter) recorded(name string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(a.home, "sessions", name, conversationFile))
	if err != nil {
		return "", false
	}
	id := strings.TrimSpace(string(b))
	return id, conversationID.MatchString(id)
}

// startWords returns the first words of the session's command and its first message.
// A resume continues the recorded conversation, with the resume prompt when the spec has one.
func (a adapter) startWords(spec session.Spec) (argv []string, prompt string, err error) {
	if !spec.Resume {
		return []string{"codex"}, spec.Prompt, nil
	}
	id, ok := a.recorded(spec.Name)
	if !ok {
		return nil, "", fmt.Errorf("codex: %s has no recorded conversation", spec.Name)
	}
	return []string{"codex", "resume", id}, cmp.Or(spec.ResumePrompt, spec.Prompt), nil
}

// forgetStart removes what an earlier start of the session recorded. A resume keeps the conversation id.
func (a adapter) forgetStart(spec session.Spec) error {
	files := []string{readyFile}
	if !spec.Resume {
		files = append(files, conversationFile)
	}
	for _, f := range files {
		err := os.Remove(filepath.Join(a.home, "sessions", spec.Name, f))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("codex: %w", err)
		}
	}
	return nil
}

// Resumes reports whether Command resumes the recorded conversation of the session.
func (a adapter) Resumes(spec session.Spec) bool {
	_, ok := a.recorded(spec.Name)
	return spec.Resume && ok
}

// Ready reports whether the SessionStart hook of the latest start of name ran. Codex runs it at the first turn.
func (a adapter) Ready(name string) bool {
	_, err := os.Stat(filepath.Join(a.home, "sessions", name, readyFile))
	return err == nil
}
