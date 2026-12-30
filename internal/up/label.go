package up

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/JacobJNilsson/simple-factory/internal/config"
)

// maxLabelLength is the most characters that a label holds, so it fits in a status header and a web page's factory list.
const maxLabelLength = 40

// InvalidLabelError reports a label text that is longer than maxLabelLength characters, is no valid UTF-8, or holds a control character.
type InvalidLabelError struct{ Text string }

func (e *InvalidLabelError) Error() string {
	return fmt.Sprintf("the label %q is not 1 to %d characters of valid UTF-8 with no control characters", e.Text, maxLabelLength)
}

// ShowLabel prints the display label of the factory that config.Home finds.
func ShowLabel(env func(string) string, stdout io.Writer) error {
	home := config.Home(env)
	name, _ := config.Describe(home, env)
	return printLabel(stdout, name, config.LabelOf(home))
}

func printLabel(stdout io.Writer, name, label string) error {
	if label == "" {
		_, err := fmt.Fprintf(stdout, "Factory %s has no label.\n", name)
		return err
	}
	_, err := fmt.Fprintf(stdout, "Factory %s is shown as %s.\n", name, label)
	return err
}

// Label sets the display label of the factory that config.Home finds, as sfy label <text> does.
// An empty text removes the label. A text that is no valid label gives an InvalidLabelError and changes nothing.
func Label(env func(string) string, stdout io.Writer, text string) error {
	text = strings.TrimSpace(text)
	if !validLabel(text) {
		return &InvalidLabelError{Text: text}
	}
	home := config.Home(env)
	name, _ := config.Describe(home, env)
	old := config.LabelOf(home)
	// The same label again is no change, so UndoLabel still brings back the label from before.
	if text == old {
		return printLabel(stdout, name, old)
	}
	if err := writePrivate(filepath.Join(home, config.PreviousLabelFile), old); err != nil {
		return err
	}
	path := filepath.Join(home, config.LabelFile)
	var err error
	if text == "" {
		err = os.Remove(path)
	} else {
		err = writePrivate(path, text)
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "The label of factory %s changed from %s to %s.\n", name, quoteLabel(old), quoteLabel(text))
	return err
}

// UndoLabel brings back the label from before the last change. A second call takes that back.
func UndoLabel(env func(string) string, stdout io.Writer) error {
	home := config.Home(env)
	previous, err := os.ReadFile(filepath.Join(home, config.PreviousLabelFile))
	if errors.Is(err, fs.ErrNotExist) {
		name, _ := config.Describe(home, env)
		return fmt.Errorf("factory %s has no earlier label to bring back", name)
	}
	if err != nil {
		return err
	}
	return Label(env, stdout, string(previous))
}

func quoteLabel(label string) string {
	if label == "" {
		return "no label"
	}
	return `"` + label + `"`
}

// writePrivate writes text as the one line of the file at path, with mode 0600.
func writePrivate(path, text string) error {
	if err := os.WriteFile(path, []byte(text+"\n"), 0o600); err != nil {
		return err
	}
	// WriteFile keeps the mode of a file that exists, so the file gets its mode here.
	return os.Chmod(path, 0o600)
}

// validLabel reports whether text may be a label. The empty text is valid, because it removes the label.
func validLabel(text string) bool {
	if !utf8.ValidString(text) || utf8.RuneCountInString(text) > maxLabelLength {
		return false
	}
	return !strings.ContainsFunc(text, unicode.IsControl)
}

// Factories prints one line for each factory folder in the factories folder: its name, its label or "-", and its working folder.
// The fields are tab-separated and the lines are in name order. It skips links and folders that record no working folder.
func Factories(env func(string) string, stdout io.Writer) error {
	dir := config.FactoriesDir(env("HOME"))
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		home := filepath.Join(dir, e.Name())
		folder := config.WorkFolder(home)
		if folder == "" {
			continue
		}
		label := config.LabelOf(home)
		if label == "" {
			label = "-"
		}
		if _, err := fmt.Fprintf(stdout, "%s\t%s\t%s\n", e.Name(), label, folder); err != nil {
			return err
		}
	}
	return nil
}
