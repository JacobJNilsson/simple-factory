package claude

import (
	"errors"
	"os"
	"sync"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/arrival"
	"github.com/JacobJNilsson/simple-factory/internal/provider/claude/transcript"
)

const (
	// transcriptWait is how long after the SessionStart hook a transcript can be missing.
	// Claude Code may create the file only with its first record.
	transcriptWait = 10 * time.Minute
	// noTranscript is why sfy cannot tell for a session whose transcript it cannot find.
	noTranscript = "no transcript"
)

// readers holds the transcript readers of each session, so each look reads only what the files got since the last one.
type readers struct {
	sync.Mutex
	bySession map[string]followed
}

// followed is the transcript that a session writes now and the one that it wrote before, whose marks still count.
type followed struct {
	path    string
	current *transcript.Reader
	// previous is nil until the session's path changes.
	previous *transcript.Reader
}

// follow returns the readers of the session, whose transcript is now at path. The caller holds the lock.
func (r *readers) follow(name, path string) followed {
	f := r.bySession[name]
	if f.current == nil || f.path != path {
		f = followed{path: path, current: transcript.Open(path), previous: f.current}
		r.bySession[name] = f
	}
	return f
}

// CanTell reports whether sfy can read signs from the session's transcript.
func (a adapter) CanTell(name string) (bool, string) {
	// No text has an empty id, so its sign is the one of a text that the transcript does not hold.
	sign := a.Signs(name, []string{""})[0]
	return sign.State != arrival.CannotTell, sign.Why
}

// Signs reads what the session's transcripts got and returns one sign for each id, in order.
func (a adapter) Signs(name string, ids []string) []arrival.Sign {
	a.readers.Lock()
	defer a.readers.Unlock()
	sign := a.signer(name)
	signs := make([]arrival.Sign, len(ids))
	for i, id := range ids {
		signs[i] = sign(id)
	}
	return signs
}

// signer reads the session's transcripts and returns the function that gives the sign of a text by its id.
// The caller holds the lock of the readers while it uses the function.
func (a adapter) signer(name string) func(id string) arrival.Sign {
	path, known := a.transcriptPath(name)
	if !known {
		return every(arrival.Sign{State: arrival.CannotTell, Why: noTranscript})
	}
	note, _ := NotePath(a.home, name)
	marker, err := os.Stat(readyPath(note))
	if err != nil {
		// The session is still starting, so it can get its texts later.
		return every(arrival.Sign{State: arrival.NotYet, Hold: true})
	}
	f := a.readers.follow(name, path)
	current := f.current.Sign
	err = f.current.Read()
	switch {
	case errors.Is(err, os.ErrNotExist) && time.Since(marker.ModTime()) < transcriptWait:
		// The reader holds no mark yet, so each text is not there yet.
	case errors.Is(err, os.ErrNotExist):
		current = every(arrival.Sign{State: arrival.CannotTell, Why: noTranscript})
	case err != nil:
		current = every(arrival.Sign{State: arrival.CannotTell, Why: err.Error()})
	}
	if f.previous == nil {
		return current
	}
	// The old file can still get late lines. A failed read keeps the marks that the reader found before.
	_ = f.previous.Read()
	return func(id string) arrival.Sign {
		if sign := f.previous.Sign(id); sign.State == arrival.Arrived {
			return sign
		}
		return current(id)
	}
}

// every returns a signer that gives each text the same sign.
func every(sign arrival.Sign) func(string) arrival.Sign {
	return func(string) arrival.Sign { return sign }
}

// transcriptPath returns the path of the session's transcript and reports whether sfy knows which file that is.
// The path is empty while sfy knows only the conversation id and no file has that name.
func (a adapter) transcriptPath(name string) (string, bool) {
	note, ok := NotePath(a.home, name)
	if !ok {
		return "", false
	}
	if recorded, err := os.ReadFile(transcriptPathFile(note)); err == nil && len(recorded) > 0 {
		return string(recorded), true
	}
	// A session that an older sfy started has no recorded path.
	id, ok := a.recordedConversation(name)
	if !ok {
		return "", false
	}
	if files := transcriptFiles(id); len(files) > 0 {
		return files[0], true
	}
	return "", true
}
