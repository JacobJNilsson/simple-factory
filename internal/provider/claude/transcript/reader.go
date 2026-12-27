package transcript

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"maps"
	"os"
	"slices"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/arrival"
)

const (
	// firstRead is how much of the end of a file the first read takes, because a text that waits for its sign is recent.
	firstRead = 64 << 20
	// maxBroken is how many broken lines in a row a transcript can hold before its format counts as unknown.
	maxBroken = 5
	// keepMark is how long a found mark stays without a Sign call for it, so the marks of settled texts do not pile up.
	keepMark = 24 * time.Hour
)

// Reader follows one transcript file and remembers the marks in it.
// It takes no lock, so one caller uses it at a time.
type Reader struct {
	path     string
	window   int64
	section  func(file io.ReaderAt, offset, length int64) *io.SectionReader
	classify func(line []byte) record
	progress progress
}

// progress is what a Reader knows about the file that it read last.
type progress struct {
	// file is nil before the first read.
	file os.FileInfo
	// offset is where the next read starts.
	offset int64
	// midLine is set while the offset is inside a line that no read takes.
	midLine bool
	// broken counts the broken lines since the last record.
	broken int
	// unknown is why the file cannot be read for signs, or empty.
	unknown string
	// marks holds, by id, the marks of given records and of records of an unknown type.
	marks map[string]mark
	// queue holds the mark ids of each text in Claude Code's queue, oldest first.
	// A text without a mark has none, and keeps its place because a dequeue names no text.
	queue [][]string
}

type mark struct {
	class class
	// asked is when the mark was found or last asked for.
	asked time.Time
}

// Open returns a Reader of the transcript at path, which need not exist yet.
func Open(path string) *Reader {
	return &Reader{
		path:     path,
		window:   firstRead,
		section:  io.NewSectionReader,
		classify: classify,
		progress: progress{marks: map[string]mark{}},
	}
}

// Read takes the whole lines that the file got since the last call, and on the first call those near its end.
// It starts over when the path holds another or a shorter file, and returns an error while the path holds none.
func (r *Reader) Read() error {
	maps.DeleteFunc(r.progress.marks, func(_ string, found mark) bool { return time.Since(found.asked) >= keepMark })
	f, err := os.Open(r.path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if r.progress.file != nil && (!os.SameFile(r.progress.file, info) || info.Size() < r.progress.offset) {
		r.progress = progress{marks: map[string]mark{}}
	}
	if r.progress.file == nil && info.Size() > r.window {
		// The byte before the window tells whether a whole line starts with the window.
		r.progress.offset, r.progress.midLine = info.Size()-r.window-1, true
	}
	r.progress.file = info
	return r.takeLines(r.section(f, r.progress.offset, info.Size()-r.progress.offset))
}

// takeLines takes each whole line of rest, which starts at the offset.
func (r *Reader) takeLines(rest io.Reader) error {
	lines := bufio.NewReader(rest)
	for {
		line, err := lines.ReadBytes('\n')
		// A line without its line feed is still being written, so the next read takes it whole.
		if errors.Is(err, io.EOF) {
			// No read takes a line that started before the window, so the next one goes on at the end.
			if r.progress.midLine {
				r.progress.offset += int64(len(line))
			}
			return nil
		}
		if err != nil {
			return err
		}
		r.progress.offset += int64(len(line))
		if r.progress.midLine {
			r.progress.midLine = false
			continue
		}
		r.take(line)
	}
}

// take checks the shape of one line and decodes it only when it can change a sign.
func (r *Reader) take(line []byte) {
	if !bytes.HasPrefix(line, []byte("{")) || !bytes.Contains(line, []byte(`"type":`)) {
		r.progress.broken++
		if r.progress.broken > maxBroken {
			r.progress.unknown = "transcript with more than 5 broken lines in a row"
		}
		return
	}
	r.progress.broken = 0
	// A dequeue record holds no mark, so every queue operation is decoded.
	if bytes.Contains(line, []byte("[sfy-id ")) || bytes.Contains(line, []byte(`"queue-operation"`)) {
		r.add(r.classify(line))
	}
}

func (r *Reader) add(rec record) {
	switch rec.class {
	case given, unknown:
		for _, id := range rec.marks {
			// No later record takes back that the model got a text.
			if r.progress.marks[id].class != given {
				r.progress.marks[id] = mark{class: rec.class, asked: time.Now()}
			}
		}
	case queued:
		r.progress.queue = append(r.progress.queue, rec.marks)
	case dequeued:
		i := 0
		if !rec.oldest {
			i = slices.IndexFunc(r.progress.queue, func(marks []string) bool { return slices.Equal(marks, rec.marks) })
		}
		if i >= 0 && i < len(r.progress.queue) {
			r.progress.queue = slices.Delete(r.progress.queue, i, i+1)
		}
	}
}

// Sign tells whether the text with the given id reached the model, as far as the lines read so far show.
func (r *Reader) Sign(id string) arrival.Sign {
	if why := r.Unknown(); why != "" {
		return arrival.Sign{State: arrival.CannotTell, Why: why}
	}
	if found, ok := r.progress.marks[id]; ok {
		found.asked = time.Now()
		r.progress.marks[id] = found
		if found.class == given {
			return arrival.Sign{State: arrival.Arrived}
		}
		return arrival.Sign{State: arrival.CannotTell, Why: "a transcript record of an unknown type holds the mark"}
	}
	waits := slices.ContainsFunc(r.progress.queue, func(marks []string) bool { return slices.Contains(marks, id) })
	return arrival.Sign{State: arrival.NotYet, Hold: waits}
}

// Unknown returns why the whole file counts as CannotTell, or an empty string.
func (r *Reader) Unknown() string { return r.progress.unknown }
