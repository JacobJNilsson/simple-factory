package lead

import (
	"strings"
	"testing"
)

// The first messages of the lead name no file, so a layer that replaces the lead-memory part decides what the lead reads.
func TestNoFirstMessageOfTheLeadNamesAFile(t *testing.T) {
	home := "/factories/web"
	for name, text := range map[string]string{
		"start":  FirstMessage(home),
		"resume": ResumeMessage(home),
		"wake":   WakeMessage(home),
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
