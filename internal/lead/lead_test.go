package lead

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/session"
)

func TestTheWakeSpecIsTheLeadSpecWithTheWakePrompt(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	home := t.TempDir()
	ld := New(home, "/work", nil, "opus", nil)

	got, err := ld.WakeSpec()

	if err != nil {
		t.Fatal(err)
	}
	want := session.Spec{
		Name: "lead", Kind: "lead", Dir: "/work", Model: "opus", Prompt: FirstMessage(home), ResumePrompt: wakeMessage(home),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if _, err := os.Stat(PromptPath(home)); err != nil {
		t.Errorf("the wake spec did not record the lead prompt: %v", err)
	}
}

// The first messages of the lead name no file, so a layer that replaces the lead-memory part decides what the lead reads.
func TestNoFirstMessageOfTheLeadNamesAFile(t *testing.T) {
	home := "/factories/web"
	for name, text := range map[string]string{
		"start":  FirstMessage(home),
		"resume": ResumeMessage(home),
		"wake":   wakeMessage(home),
	} {
		if !strings.Contains(text, home) || !strings.Contains(text, "memory section") {
			t.Errorf("%s message %q does not name the folder and the memory section", name, text)
		}
		for _, file := range []string{"notes.md", "status.md"} {
			if strings.Contains(text, file) {
				t.Errorf("%s message %q names %s", name, text, file)
			}
		}
	}
}
