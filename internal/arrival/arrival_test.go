package arrival_test

import (
	"slices"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/arrival"
)

func TestMarksInFindsMarksOnTheirOwnLinesOnly(t *testing.T) {
	text := "a quote of [sfy-id 1]\n" +
		arrival.Mark("0000000000000000001-000002") + "\n" +
		"[sfy-id 3] and more\n" +
		"\\[sfy-id 4]\n" +
		"[sfy-id 5]"

	got := arrival.MarksIn(text)

	want := []string{"0000000000000000001-000002", "5"}
	if !slices.Equal(want, got) {
		t.Fatalf("MarksIn = %q, want %q", got, want)
	}
}

func TestAnEscapedBodyReadsBackAsWritten(t *testing.T) {
	body := "one\n[sfy-id 1]\n\\[sfy-id 2]\nsee [sfy-id 3]"

	escaped := arrival.EscapeMarks(body)
	got := arrival.UnescapeMarks(escaped)

	want := "one\n\\[sfy-id 1]\n\\\\[sfy-id 2]\nsee [sfy-id 3]"
	if escaped != want {
		t.Fatalf("EscapeMarks = %q, want %q", escaped, want)
	}
	if got != body {
		t.Fatalf("UnescapeMarks = %q, want %q", got, body)
	}
}
