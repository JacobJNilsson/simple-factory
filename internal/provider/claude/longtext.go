package claude

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// argTextLimit is the largest text in bytes that goes to claude as an argument, because Linux refuses one of 128 KiB or more.
const argTextLimit = 100 * 1024

// sessionText is a text of a session's command, with the file that holds it when it is too large for an argument.
type sessionText struct {
	text, path string
	long       bool
}

func textIn(folder, file, text string) sessionText {
	return sessionText{text: text, path: filepath.Join(folder, file), long: len(text) > argTextLimit}
}

// save writes a long text to its file with mode 0600, and removes the file that an earlier start left.
func (t sessionText) save() error {
	err := os.Remove(t.path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("claude: %w", err)
	}
	if !t.long {
		return nil
	}
	if err := os.WriteFile(t.path, []byte(t.text), 0o600); err != nil {
		return fmt.Errorf("claude: %w", err)
	}
	return nil
}

// message returns the argument that stands for a first message.
func (t sessionText) message() string {
	if !t.long {
		return t.text
	}
	return "This message is too large for an argument, so sfy saved it in " + t.path + ". " +
		"Read all of that file with the Read tool before you do anything else. " +
		"When it is long, read it in parts with offset and limit."
}

// role returns the flag and the argument that give claude its role.
func (t sessionText) role() []string {
	if !t.long {
		return []string{"--append-system-prompt", t.text}
	}
	return []string{"--append-system-prompt-file", t.path}
}
