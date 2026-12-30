package lead

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/launcher"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

func TestTheWakeSpecIsTheLeadSpecWithTheWakePrompt(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	home := t.TempDir()
	ld := New(home, "/work", nil, true, "opus", &recorder{})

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

// recorder keeps the spec that Start or Command passes to it.
type recorder struct {
	// Launcher stays nil, because Start, Command and WakeSpec call only the three methods below.
	launcher.Launcher
	spec session.Spec
}

func (r *recorder) Rules(string) map[string]string {
	return map[string]string{"delivery": " by the adapter"}
}

func (r *recorder) StartLead(spec session.Spec) (bool, error) {
	r.spec = spec
	return true, nil
}

func (r *recorder) LeadCommand(spec session.Spec) ([]string, bool, error) {
	r.spec = spec
	return []string{"claude"}, true, nil
}

func TestStartAndCommandRecordThePromptAndResumeWithTheResumeMessage(t *testing.T) {
	for name, call := range map[string]func(Lead) error{
		"Start":   func(ld Lead) error { _, err := ld.Start(); return err },
		"Command": func(ld Lead) error { _, _, err := ld.Command(); return err },
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			home := t.TempDir()
			r := &recorder{}

			err := call(New(home, "/work", nil, true, "opus", r))
			if err != nil {
				t.Fatalf("%s: %s", name, err)
			}

			want := session.Spec{
				Name: "lead", Kind: "lead", Dir: "/work", Model: "opus", Prompt: FirstMessage(home), ResumePrompt: resumeMessage(home),
			}
			if !reflect.DeepEqual(r.spec, want) {
				t.Errorf("got %+v, want %+v", r.spec, want)
			}
			prompt, err := os.ReadFile(PromptPath(home))
			if err != nil {
				t.Fatalf("recorded prompt: %s", err)
			}
			if !strings.Contains(string(prompt), "notes and messages by the adapter") {
				t.Errorf("the recorded prompt lacks the adapter's text: %q", prompt)
			}
		})
	}
}

// The first messages of the lead name no file, so a layer that replaces the lead-memory part decides what the lead reads.
func TestNoFirstMessageOfTheLeadNamesAFile(t *testing.T) {
	home := "/factories/web"
	for name, text := range map[string]string{
		"start":  FirstMessage(home),
		"resume": resumeMessage(home),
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
