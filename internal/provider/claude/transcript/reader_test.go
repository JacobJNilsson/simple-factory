package transcript

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/arrival"
)

const (
	prompt   = `{"type":"user","message":{"content":"a\n[sfy-id 1]"}}` + "\n"
	unmarked = `{"type":"assistant","message":{"content":"ok"}}` + "\n"
)

// write replaces the content of the file at path and keeps its inode.
func write(t *testing.T, path, content string) {
	t.Helper()
	err := os.WriteFile(path, []byte(content), 0o600)
	if err != nil {
		t.Fatalf("WriteFile: %s", err)
	}
}

// transcriptFile returns the path of a new transcript with the given content.
func transcriptFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "transcript.jsonl")
	write(t, path, content)
	return path
}

func TestSign(t *testing.T) {
	const (
		enqueue      = `{"type":"queue-operation","operation":"enqueue","content":"[sfy-id 1]"}` + "\n"
		otherEnqueue = `{"type":"queue-operation","operation":"enqueue","content":"a task ended"}` + "\n"
		dequeue      = `{"type":"queue-operation","operation":"dequeue"}` + "\n"
		remove       = `{"type":"queue-operation","operation":"remove","content":"[sfy-id 1]"}` + "\n"
		otherRemove  = `{"type":"queue-operation","operation":"remove","content":"a task ended"}` + "\n"
		unknownType  = `{"type":"queued_input","items":["[sfy-id 1]"]}` + "\n"
	)
	held := arrival.Sign{State: arrival.NotYet, Hold: true}
	notYet := arrival.Sign{State: arrival.NotYet}
	arrived := arrival.Sign{State: arrival.Arrived}
	unknownRecord := arrival.Sign{State: arrival.CannotTell, Why: "a transcript record of an unknown type holds the mark"}
	tests := []struct {
		name string
		path string
		id   string
		want arrival.Sign
	}{
		{name: "no record holds the mark", path: transcriptFile(t, unmarked), id: "1", want: notYet},
		{name: "queued", path: transcriptFile(t, enqueue), id: "1", want: held},
		{name: "queued and then given", path: transcriptFile(t, enqueue+prompt), id: "1", want: arrived},
		{name: "removed from the queue", path: transcriptFile(t, enqueue+remove), id: "1", want: notYet},
		{name: "dequeued", path: transcriptFile(t, enqueue+dequeue), id: "1", want: notYet},
		{name: "dequeue takes the older text", path: transcriptFile(t, otherEnqueue+enqueue+dequeue), id: "1", want: held},
		{name: "remove of another text", path: transcriptFile(t, enqueue+otherEnqueue+otherRemove), id: "1", want: held},
		{name: "dequeue of an empty queue", path: transcriptFile(t, dequeue+enqueue), id: "1", want: held},
		{name: "unknown record", path: transcriptFile(t, unknownType), id: "1", want: unknownRecord},
		{name: "given and then an unknown record", path: transcriptFile(t, prompt+unknownType), id: "1", want: arrived},
		{name: "unknown record of another text", path: transcriptFile(t, `{"type":"queued_input","items":["[sfy-id 2]"]}`+"\n"+prompt), id: "1", want: arrived},
		{name: "mark before a compaction", path: filepath.Join("testdata", "resume-compact.jsonl"), id: "0000000000000000001-000010", want: arrived},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := Open(tc.path)
			err := r.Read()
			if err != nil {
				t.Fatalf("Read: %s", err)
			}

			got := r.Sign(tc.id)

			if got != tc.want {
				t.Fatalf("Sign = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestASecondReadStartsAfterTheLastWholeLine(t *testing.T) {
	path := transcriptFile(t, unmarked+prompt[:20])
	r := Open(path)
	err := r.Read()
	if err != nil {
		t.Fatalf("Read: %s", err)
	}
	first := r.Sign("1")
	start := int64(-1)
	r.section = func(file io.ReaderAt, offset, length int64) *io.SectionReader {
		start = offset
		return io.NewSectionReader(file, offset, length)
	}
	write(t, path, unmarked+prompt)

	err = r.Read()
	if err != nil {
		t.Fatalf("Read: %s", err)
	}

	second, want := r.Sign("1"), int64(len(unmarked))
	if first.State != arrival.NotYet || second.State != arrival.Arrived || start != want {
		t.Fatalf("states = %d then %d, start %d, want NotYet then Arrived, start %d", first.State, second.State, start, want)
	}
}

func TestAnotherFileAtThePathIsReadFromTheStart(t *testing.T) {
	const next = `{"type":"user","message":{"content":"[sfy-id 2]"}}` + "\n"
	tests := []struct {
		name    string
		replace func(t *testing.T, path string)
	}{
		{name: "shorter file", replace: func(t *testing.T, path string) { write(t, path, next) }},
		{name: "another inode", replace: func(t *testing.T, path string) {
			other := transcriptFile(t, next+unmarked+unmarked)
			err := os.Rename(other, path)
			if err != nil {
				t.Fatalf("Rename: %s", err)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := transcriptFile(t, unmarked+prompt)
			r := Open(path)
			err := r.Read()
			if err != nil {
				t.Fatalf("Read: %s", err)
			}
			tc.replace(t, path)

			err = r.Read()
			if err != nil {
				t.Fatalf("Read: %s", err)
			}

			old, found := r.Sign("1"), r.Sign("2")
			if old.State != arrival.NotYet || found.State != arrival.Arrived {
				t.Fatalf("states = %d and %d, want NotYet and Arrived", old.State, found.State)
			}
		})
	}
}

func TestWhatAReadDecodesAndWhenTheFileIsUnknown(t *testing.T) {
	const garbage = "not a record\n"
	notYet := arrival.Sign{State: arrival.NotYet}
	broken := arrival.Sign{State: arrival.CannotTell, Why: "transcript with more than 5 broken lines in a row"}
	tests := []struct {
		name    string
		lines   string
		decodes int
		want    arrival.Sign
	}{
		{name: "only the line with a mark is decoded", lines: strings.Repeat(unmarked, 100) + prompt, decodes: 1, want: notYet},
		{name: "6 broken lines", lines: strings.Repeat(garbage, 6), want: broken},
		{name: "6 broken lines and then a record", lines: strings.Repeat(garbage, 6) + unmarked, want: broken},
		{name: "a record between broken lines", lines: strings.Repeat(garbage, 5) + unmarked + garbage, want: notYet},
		{name: "objects without a type", lines: strings.Repeat("{}\n", 6), want: broken},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := Open(transcriptFile(t, tc.lines))
			decodes := 0
			r.classify = func(line []byte) record {
				decodes++
				return classify(line)
			}

			err := r.Read()
			if err != nil {
				t.Fatalf("Read: %s", err)
			}

			got, sign := r.Unknown(), r.Sign("none")
			if got != tc.want.Why || sign != tc.want || decodes != tc.decodes {
				t.Fatalf("Unknown = %q, Sign = %+v, decodes = %d, want %+v and %d", got, sign, decodes, tc.want, tc.decodes)
			}
		})
	}
}

// Each row holds the mark 1 before the window, and wants the mark 2 found.
func TestTheFirstReadTakesTheLinesThatStartInTheWindow(t *testing.T) {
	const (
		next    = `{"type":"user","message":{"content":"[sfy-id 2]"}}` + "\n"
		older   = `{"type":"queue-operation","operation":"enqueue","content":"a task ended"}` + "\n"
		waiting = `{"type":"queue-operation","operation":"enqueue","content":"[sfy-id 3]"}` + "\n"
		dequeue = `{"type":"queue-operation","operation":"dequeue"}` + "\n"
	)
	garbage := strings.Repeat("not a record\n", maxBroken)
	long := strings.Repeat("x", 500)
	tests := []struct {
		name  string
		first string
		// then is the content at the second read, or empty for one read only.
		then   string
		window int
	}{
		{name: "the window starts with a whole line", first: prompt + unmarked + next, window: len(unmarked + next)},
		{name: "the first partial line counts as no broken line", first: prompt + garbage + next, window: len(garbage+next) + 5},
		{name: "later lines are read", first: prompt + unmarked, then: prompt + unmarked + next, window: len(unmarked)},
		{name: "a shorter file starts over", first: long + "\n" + unmarked, then: prompt + next, window: len(next)},
		{name: "a window without a line feed", first: prompt + long, then: prompt + long + "x\n" + garbage + next, window: 100},
		// The dequeue names no text, so it takes the oldest one that the reader knows.
		{name: "a dequeue of a text before the window", first: prompt + older + waiting + dequeue + next, window: len(waiting + dequeue + next)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := transcriptFile(t, tc.first)
			r := Open(path)
			r.window = int64(tc.window)
			err := r.Read()
			if err != nil {
				t.Fatalf("Read: %s", err)
			}
			if tc.then != "" {
				write(t, path, tc.then)
				err = r.Read()
				if err != nil {
					t.Fatalf("Read: %s", err)
				}
			}

			got := []arrival.Sign{r.Sign("1"), r.Sign("2"), r.Sign("3")}

			want := []arrival.Sign{{State: arrival.NotYet}, {State: arrival.Arrived}, {State: arrival.NotYet}}
			if !slices.Equal(got, want) {
				t.Fatalf("signs of 1, 2 and 3 = %+v, want %+v", got, want)
			}
		})
	}
}

func TestAMarkThatNobodyAsksForIsDroppedAfterADay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := Open(transcriptFile(t, prompt))
		var got []arrival.State

		// The third answer comes 46 hours after the read that found the mark, and 23 after the last Sign.
		for _, pause := range []time.Duration{0, 23 * time.Hour, 23 * time.Hour, 24 * time.Hour} {
			time.Sleep(pause)
			err := r.Read()
			if err != nil {
				t.Fatalf("Read: %s", err)
			}
			got = append(got, r.Sign("1").State)
		}

		want := []arrival.State{arrival.Arrived, arrival.Arrived, arrival.Arrived, arrival.NotYet}
		if !slices.Equal(got, want) {
			t.Fatalf("states = %v, want %v", got, want)
		}
	})
}
