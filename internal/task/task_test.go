package task_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/task"
)

func TestParseFailsNamingGoalWhenGoalIsMissing(t *testing.T) {
	md := "# Fix it\n\n## Description\n\nBroken.\n"

	_, err := task.Parse(md)

	assertMissing(t, err, "Goal")
}

func TestParseFailsNamingTitleWhenTitleIsMissing(t *testing.T) {
	md := "\n"

	_, err := task.Parse(md)

	assertMissing(t, err, "Title")
}

func TestParseFailsNamingDescriptionWhenDescriptionIsEmpty(t *testing.T) {
	md := "# Fix it\n\n## Description\n\n## Goal\n\nFixed.\n"

	_, err := task.Parse(md)

	assertMissing(t, err, "Description")
}

func TestParseReadsOptionalSections(t *testing.T) {
	md := "# Fix it\n\n## Description\n\nBroken.\n\n## Goal\n\nFixed.\n\n## Repo\n\ngit@example.com:x/y.git\n\n## Check\n\nmake check\n\n## Protected\n\n- a/b\n- c.go\n"

	got, err := task.Parse(md)

	if err != nil {
		t.Fatal(err)
	}
	want := task.Task{Title: "Fix it", Description: "Broken.", Goal: "Fixed.", Repo: "git@example.com:x/y.git", Check: "make check", Protected: []string{"a/b", "c.go"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestParseReadsThePushSection(t *testing.T) {
	base := "# A\n\n## Description\n\nd\n\n## Goal\n\ng\n"
	got, err := task.Parse(base + "\n## Push\n\nHold\n")
	if err != nil || got.Push != task.PushHold {
		t.Fatalf("got %+v, %v", got, err)
	}
	if none, err := task.Parse(base); err != nil || none.Push != "" {
		t.Fatalf("got %+v, %v", none, err)
	}
	if _, err := task.Parse(base + "\n## Push\n\nlater\n"); err == nil {
		t.Fatal("an unknown push value passed")
	}
}

func TestParseReadsTheBranchSection(t *testing.T) {
	base := "# A\n\n## Description\n\nd\n\n## Goal\n\ng\n"

	got, err := task.Parse(base + "\n## Repo\n\nr\n\n## Branch\n\nchore/drop-parts\n")

	if err != nil || got.Existing != "chore/drop-parts" {
		t.Fatalf("got %q, %v", got.Existing, err)
	}
}

func TestParseRefusesABranchSectionWithoutARepo(t *testing.T) {
	_, err := task.Parse("# A\n\n## Description\n\nd\n\n## Goal\n\ng\n\n## Branch\n\nfeat/x\n")

	assertFormat(t, err, "no ## Repo section for", "Branch")
}

func TestParseRefusesAnInvalidOrMultiLineBranch(t *testing.T) {
	base := "# A\n\n## Description\n\nd\n\n## Goal\n\ng\n\n## Repo\n\nr\n\n## Branch\n\n"
	for _, name := range []string{"-x", "a b", "a..b", "a/", "x.lock", "a*"} {
		_, err := task.Parse(base + name + "\n")
		assertFormat(t, err, "invalid section", "Branch")
	}
	_, err := task.Parse(base + "a\nb\n")
	assertFormat(t, err, "more than one line in", "Branch")
}

func TestParseReadsAfterAsCommaSpaceOrLineSeparatedIds(t *testing.T) {
	for _, after := range []string{"t1, t2", "t1 t2", "t1\nt2", "- t1\n- t2", "t1,t2\n"} {
		got, err := task.Parse("# A\n\n## Description\n\nd\n\n## Goal\n\ng\n\n## After\n\n" + after + "\n")

		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got.After, []string{"t1", "t2"}) {
			t.Errorf("%q gave %v", after, got.After)
		}
	}
}

func TestMarkdownRoundTripKeepsEveryField(t *testing.T) {
	tests := []struct {
		name string
		in   task.Task
	}{
		{"every field without a push", task.Task{
			Title:               "Fix it",
			Description:         "Broken.\n\nSecond paragraph.",
			Goal:                "Fixed.",
			Repo:                "git@example.com:x/y.git",
			Check:               "make check",
			Protected:           []string{"a/b", "c.go"},
			After:               []string{"t1", "t4"},
			Existing:            "chore/drop-parts",
			UnsandboxedCommands: []string{"make test", "docker compose *"},
			Extra:               "## Notes\n\nSome notes.\n\n## Links\n\n- one\n- two",
		}},
		{"a held task", task.Task{Title: "Fix it", Description: "Broken.", Goal: "Fixed.", Push: task.PushHold}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := task.Parse(tt.in.Markdown())

			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.in) {
				t.Fatalf("got %+v, want %+v", got, tt.in)
			}
		})
	}
}

func TestAsksPush(t *testing.T) {
	tests := []struct {
		push task.Push
		want bool
	}{
		{"", true},
		{task.PushHold, true},
	}
	for _, tt := range tests {
		if got := (task.Task{Push: tt.push}).AsksPush(); got != tt.want {
			t.Errorf("push %q: AsksPush is %v, want %v", tt.push, got, tt.want)
		}
	}
}

func assertMissing(t *testing.T, err error, section string) {
	t.Helper()
	var missing *task.MissingError
	if !errors.As(err, &missing) || missing.Section != section {
		t.Fatalf("want a MissingError for %s, got %v", section, err)
	}
}

func assertFormat(t *testing.T, err error, problem, section string) {
	t.Helper()
	var bad *task.FormatError
	if !errors.As(err, &bad) || bad.Problem != problem || bad.Section != section {
		t.Fatalf("want a FormatError %s %s, got %v", problem, section, err)
	}
}

func TestParseFailsOnADuplicateSection(t *testing.T) {
	for _, name := range []string{"Description", "Goal", "Repo", "Check", "Protected", "Unsandboxed"} {
		md := "# T\n\n## Description\n\nD.\n\n## Goal\n\nG.\n\n## " + name + "\n\nx\n\n## " + name + "\n\ny\n"

		_, err := task.Parse(md)

		assertFormat(t, err, "duplicate section", name)
	}
}

func TestParseFailsOnTextBeforeTheTitle(t *testing.T) {
	md := "Stray line.\n# T\n\n## Description\n\nD.\n\n## Goal\n\nG.\n"

	_, err := task.Parse(md)

	assertFormat(t, err, "text before the title", "")
}

func TestParseFailsOnASectionHeadingBeforeTheTitle(t *testing.T) {
	md := "## Description\n\nD.\n\n# T\n\n## Goal\n\nG.\n"

	_, err := task.Parse(md)

	assertFormat(t, err, "text before the title", "")
}

func TestParseKeepsATitleLineInsideDescriptionAsText(t *testing.T) {
	in := task.Task{Title: "T", Description: "Do this.\n\n# Steps\n\n1. One.", Goal: "G."}

	got, err := task.Parse(in.Markdown())

	if err != nil || !reflect.DeepEqual(got, in) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestParseReadsACRLFFileLikeAnLFFile(t *testing.T) {
	in := task.Task{Title: "T", Description: "Line one.\nLine two.", Goal: "G.", Protected: []string{"a"}, Extra: "## Notes\n\nN."}
	crlf := strings.ReplaceAll(in.Markdown(), "\n", "\r\n")

	got, err := task.Parse(crlf)

	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("got %+v, want %+v", got, in)
	}
}

func TestParseKeepsAGoalHeadingInsideATildeFenceInDescription(t *testing.T) {
	md := "# T\n\n## Description\n\nSee:\n\n~~~md\n## Goal\n~~~\n\n## Goal\n\nG.\n"

	got, err := task.Parse(md)

	if err != nil {
		t.Fatal(err)
	}
	if got.Goal != "G." || !strings.Contains(got.Description, "~~~md\n## Goal\n~~~") {
		t.Fatalf("got %+v", got)
	}
}

func TestParseTreatsAnIndentedFenceAsAFence(t *testing.T) {
	md := "# T\n\n## Description\n\n   ```\n## Goal\n   ```\n\n## Goal\n\nG.\n"

	got, err := task.Parse(md)

	if err != nil || got.Goal != "G." {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestParseDoesNotCloseAFenceWithALineThatHasAnInfoString(t *testing.T) {
	md := "# T\n\n## Description\n\n```\n```go\n## Goal\n```\n\n## Goal\n\nG.\n"

	got, err := task.Parse(md)

	if err != nil || got.Goal != "G." {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestParseGivesANilSliceForAnEmptyProtectedSection(t *testing.T) {
	md := "# T\n\n## Description\n\nD.\n\n## Goal\n\nG.\n\n## Protected\n"

	got, err := task.Parse(md)

	if err != nil || got.Protected != nil {
		t.Fatalf("got %#v, %v", got.Protected, err)
	}
}

func TestFactorySourceNamesOnlyTheLeadOfAnotherFactory(t *testing.T) {
	if got := (task.Task{Source: "a/lead"}).FactorySource(); got != "a/lead" {
		t.Fatalf("a/lead gives %q", got)
	}
	for _, source := range []string{"lead", "operator", "drop:alerts", "a/worker-t1", "a/b/lead", "/lead"} {
		if got := (task.Task{Source: source}).FactorySource(); got != "" {
			t.Fatalf("%s gives %q", source, got)
		}
	}
}

func TestShownTitleNamesTheLeadOfAnotherFactory(t *testing.T) {
	got := task.Task{Title: "Fix it", Source: "a/lead"}.ShownTitle()

	if got != "Fix it (from a/lead)" {
		t.Fatalf("got %q", got)
	}
}

func TestLabelNamesWhatTheTaskWaitsFor(t *testing.T) {
	dep := task.Task{ID: "t6", State: task.Working}
	tests := []struct {
		name string
		task task.Task
		want string
	}{
		{"a queued task after another", task.Task{ID: "t7", State: task.Queued, After: []string{"t6"}}, "queued (after t6)"},
		{"a running check", task.Task{ID: "t7", State: task.Review, Checking: true}, "review (check runs)"},
		{"a slot wait", task.Task{ID: "t7", State: task.Working, SlotWait: time.Unix(100, 0)}, "working (waits for a slot)"},
		{"no wait", task.Task{ID: "t7", State: task.Working}, "working"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			all := []task.Task{dep, tt.task}

			if got := tt.task.Label(all); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestParseReadsTheUnsandboxedCommandPatterns(t *testing.T) {
	md := "# T\n\n## Description\n\nD.\n\n## Goal\n\nG.\n\n## Unsandboxed\n\n- make test\ndocker compose *\n- `go test ./...`\n"

	got, err := task.Parse(md)

	if err != nil {
		t.Fatalf("Parse: %s", err)
	}
	want := []string{"make test", "docker compose *", "go test ./..."}
	if !reflect.DeepEqual(got.UnsandboxedCommands, want) {
		t.Fatalf("patterns %q, want %q", got.UnsandboxedCommands, want)
	}
	if got.Extra != "" {
		t.Fatalf("extra %q, want none", got.Extra)
	}
}

func TestParseRefusesAnUnsandboxedSectionThatWidensTheRule(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		problem string
	}{
		{"a wildcard in the command name", "- * test", "a command name with * in"},
		{"a Bash wrapper", "- Bash(make test)", "a Bash(...) wrapper in"},
		{"a code fence", "```\nmake test\n```", "a code fence in"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			md := "# T\n\n## Description\n\nD.\n\n## Goal\n\nG.\n\n## Unsandboxed\n\n" + tt.body + "\n"

			_, err := task.Parse(md)

			assertFormat(t, err, tt.problem, "Unsandboxed")
		})
	}
}
