package claude

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
)

// NotePath returns the note file of a session and reports whether name is a valid session name.
func NotePath(home, name string) (string, bool) {
	if !sessionName.MatchString(name) {
		return "", false
	}
	return filepath.Join(home, "sessions", name, "note.md"), true
}

// readyPath returns the marker that the SessionStart hook writes when it runs in the session.
func readyPath(noteFile string) string { return filepath.Join(filepath.Dir(noteFile), "hooks-ready") }

// transcriptPathFile is where the note-watch hook records the path of the session's transcript.
func transcriptPathFile(noteFile string) string {
	return filepath.Join(filepath.Dir(noteFile), "transcript-path")
}

// Ready reports whether the running session of name runs the note hooks.
// Only the SessionStart hook writes the marker, and a new start removes it. So a session that an older sfy started never has it.
func Ready(home, name string) bool {
	path, ok := NotePath(home, name)
	if !ok {
		return false
	}
	_, err := os.Stat(readyPath(path))
	return err == nil
}

// Ready reports whether the SessionStart hook of the latest start of name ran.
func (a adapter) Ready(name string) bool { return Ready(a.home, name) }

// Deliver appends text to the note file of the session. The session's FileChanged hook should then take it.
// The text counts as delivered only when the hook takes it, so the caller must check that.
// A non-empty id names the stored message that the text carries, and the drain delivers the text only while that message is unread.
// It returns false when the session's hooks never ran, because no hook watches such a session's note file.
func (a adapter) Deliver(name, text, id string) (bool, error) {
	return a.deliver(name, func(path string) error { return AppendNote(path, id, text) })
}

// DeliverNote is Deliver for a plain note that has an id. The drain delivers the text only while the stored text of the note is queued.
func (a adapter) DeliverNote(name, text, id string) (bool, error) {
	return a.deliver(name, func(path string) error { return appendEntry(path, noteIDHeader+id+headerEnd, text) })
}

// deliver runs write on the note file of the session, when its hooks ran.
func (a adapter) deliver(name string, write func(path string) error) (bool, error) {
	if !Ready(a.home, name) {
		return false, nil
	}
	path, _ := NotePath(a.home, name)
	if err := write(path); err != nil {
		return false, fmt.Errorf("claude: %w", err)
	}
	return true, nil
}

// removeStaleNote deletes the note file, its lock and the transcript path of an earlier session with the same name.
// A new session must not read a note that was meant for its predecessor, and it writes a transcript of its own.
func removeStaleNote(home, name string) error {
	path, ok := NotePath(home, name)
	if !ok {
		return nil
	}
	for _, p := range []string{path, path + ".lock", path + ".taken", path + ".taken.new", transcriptPathFile(path)} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("claude: %w", err)
		}
	}
	return nil
}

// Stuck reports whether the note file of a session holds text that no hook will drain.
func (a adapter) Stuck(name string) bool {
	return !Ready(a.home, name) && a.Pending(name)
}

// Pending reports whether the note file of a session holds text that no drain took yet.
func (a adapter) Pending(name string) bool {
	path, ok := NotePath(a.home, name)
	if !ok {
		return false
	}
	for _, p := range []string{path, path + ".taken", path + ".taken.new"} {
		if fi, err := os.Stat(p); err == nil && fi.Size() > 0 {
			return true
		}
	}
	return false
}

// Drain takes the stuck notes that are no stored message and returns their text, with or without an id.
// A stored message stays unread, so sfy inbox shows it from the store.
func (a adapter) Drain(name string) (string, error) {
	path, ok := NotePath(a.home, name)
	if !ok || Ready(a.home, name) {
		return "", nil
	}
	if _, err := os.Stat(filepath.Dir(path)); errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	var texts []string
	err := DrainNote(path, func(entries []Entry) error {
		for _, e := range entries {
			if e.ID == "" || e.Note {
				texts = append(texts, e.Text)
			}
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("claude: %w", err)
	}
	return strings.Join(texts, "\n\n"), nil
}

// lockNote takes an exclusive lock for the note file at path and returns the function that releases it.
// The lock keeps an append out of a drain, so a note never lands in a file that a drain already read.
func lockNote(path string) (func(), error) {
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}

const (
	noteHeader    = "<!-- sfy-note -->"
	noteIDHeader  = "<!-- sfy-note "
	messageHeader = "<!-- sfy-message "
	headerEnd     = " -->"
)

// headerLike matches a line that starts like a header, also behind backslashes.
// The note file holds such a body line with one more backslash, so that no body line reads as a header.
var headerLike = regexp.MustCompile(`(?m)^\\*<!-- sfy-`)

// Entry is one note of a note file.
type Entry struct {
	// ID names the stored message that the text carries, or the stored text of a plain note. A plain note of an older sfy has none.
	ID, Text string
	// Note is true when ID names a plain note.
	Note bool
}

// AppendNote adds a note to the note file at path and creates the file when it is missing.
// A header line before the text keeps the entries apart. A file from an older sfy has no header and counts as one plain note.
// A message that the file already holds is not added again, so a resend does not grow the file.
func AppendNote(path, id, text string) error {
	header := noteHeader
	if id != "" {
		header = messageHeader + id + headerEnd
	}
	return appendEntry(path, header, text)
}

// appendEntry adds text below header. A header with an id that the file already holds adds nothing.
func appendEntry(path, header, text string) error {
	unlock, err := lockNote(path)
	if err != nil {
		return err
	}
	defer unlock()
	if header != noteHeader {
		if b, err := os.ReadFile(path); err == nil && slices.Contains(strings.Split(string(b), "\n"), header) {
			return nil
		}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	body := headerLike.ReplaceAllString(strings.TrimRight(text, "\n"), `\$0`)
	_, werr := f.WriteString(header + "\n" + body + "\n\n")
	return errors.Join(werr, f.Close())
}

// DrainNote gives the entries of the note file at path to read and then empties the file in place.
// The file keeps its path and inode, so the watch that Claude Code holds on it survives every drain.
// A file that an older sfy left behind comes first. read gets no entries when no note waits.
// The file holds the notes while read runs, so sfy does not count them as taken yet. read must not add or drain a note, because DrainNote holds the lock.
// When read fails, the file keeps the notes.
func DrainNote(path string, read func([]Entry) error) error {
	unlock, err := lockNote(path)
	if err != nil {
		return err
	}
	defer unlock()
	leftovers := []string{path + ".taken", path + ".taken.new"}
	var out strings.Builder
	for _, p := range append(leftovers, path) {
		b, err := os.ReadFile(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		out.Write(b)
	}
	// Nothing is emptied or removed until every read worked, so a failed drain loses nothing.
	if err := read(parseEntries(out.String())); err != nil {
		return err
	}
	return emptyNote(path, leftovers)
}

// emptyNote empties the note file at path in place and removes the files that an older sfy left behind.
func emptyNote(path string, leftovers []string) error {
	if err := os.Truncate(path, 0); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, p := range leftovers {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// parseEntries splits the text of a note file at its header lines. Text before the first header is one plain note.
func parseEntries(text string) []Entry {
	var entries []Entry
	var cur *Entry
	var body []string
	flush := func() {
		if cur == nil {
			return
		}
		cur.Text = strings.TrimSpace(strings.Join(body, "\n"))
		if cur.Text != "" {
			entries = append(entries, *cur)
		}
		cur, body = nil, nil
	}
	for _, line := range strings.Split(text, "\n") {
		switch {
		case line == noteHeader:
			flush()
			cur = &Entry{}
		case strings.HasPrefix(line, messageHeader) && strings.HasSuffix(line, headerEnd):
			flush()
			cur = &Entry{ID: strings.TrimSuffix(strings.TrimPrefix(line, messageHeader), headerEnd)}
		case strings.HasPrefix(line, noteIDHeader) && strings.HasSuffix(line, headerEnd):
			flush()
			cur = &Entry{ID: strings.TrimSuffix(strings.TrimPrefix(line, noteIDHeader), headerEnd), Note: true}
		default:
			if cur == nil {
				cur = &Entry{}
			}
			if headerLike.MatchString(line) {
				line = strings.TrimPrefix(line, `\`)
			}
			body = append(body, line)
		}
	}
	flush()
	return entries
}

// WatchNote makes sure that the note file at path exists and records that the session runs the note hooks.
// It returns the hook output that asks Claude Code to watch the file, for the named event.
// An event other than CwdChanged counts as SessionStart. A non-empty transcript is recorded as the path of the session's transcript.
// All steps are safe to repeat when the folder changes.
func WatchNote(path, event, transcript string) (string, error) {
	if event != "CwdChanged" {
		event = "SessionStart"
	}
	// The path goes first, so a session that counts as ready has it.
	if transcript != "" {
		if err := os.WriteFile(transcriptPathFile(path), []byte(transcript), 0o600); err != nil {
			return "", fmt.Errorf("claude: %w", err)
		}
	}
	if err := os.WriteFile(readyPath(path), nil, 0o600); err != nil {
		return "", fmt.Errorf("claude: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return "", fmt.Errorf("claude: %w", err)
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("claude: %w", err)
	}
	b, err := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": event, "watchPaths": []string{path},
	}})
	return string(b), err
}
