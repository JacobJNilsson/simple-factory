package up

import (
	"os"
	"reflect"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/lead"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

func TestTheWakeSpecIsTheLeadSpecWithTheWakePrompt(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	home := t.TempDir()
	o := options{home: home, dir: "/work", config: config.Config{Models: config.Models{Lead: "opus"}}}

	got, err := o.wakeSpec()()

	if err != nil {
		t.Fatal(err)
	}
	want := session.Spec{
		Name: "lead", Kind: "lead", Dir: "/work", Model: "opus", Prompt: lead.FirstMessage(home), ResumePrompt: lead.WakeMessage(home),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if _, err := os.Stat(lead.PromptPath(home)); err != nil {
		t.Errorf("the wake spec did not record the lead prompt: %v", err)
	}
}
