package launcher

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/provider"
	"github.com/JacobJNilsson/simple-factory/internal/provider/claude"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

var update = flag.Bool("update", false, "rewrite the golden files")

var errRoleRead = errors.New("the test read the role")

// roleReader is the Claude Code adapter, except that Command keeps the role prompt and starts nothing.
type roleReader struct {
	provider.Provider
	role *string
}

func (r roleReader) Command(s provider.Session) (provider.Command, error) {
	*r.role = s.Role
	return provider.Command{}, errRoleRead
}

func (roleReader) Preflight(string) error { return nil }

func (roleReader) Trust(string) error { return nil }

func TestTheBuiltInPromptsOfAClaudeCodeSession(t *testing.T) {
	tests := []session.Spec{
		{Name: "worker-t1", Kind: "worker", HasRepo: true},
		{Name: "review-t1-1", Kind: "reviewer"},
		{Name: "lead", Kind: "lead"},
	}
	for _, spec := range tests {
		t.Run(spec.Kind, func(t *testing.T) {
			var got string
			adapter := roleReader{Provider: claude.New(config.Config{}, t.TempDir(), testBin, nil), role: &got}
			o := testOptions(t, adapter, nil)
			o.QuickList = true
			l := WithAdapters(&fakeMux{}, o)
			golden := filepath.Join("testdata", spec.Kind+".golden")

			var err error
			if spec.Kind == "lead" {
				_, _, err = l.LeadCommand(spec)
			} else {
				err = l.Start(spec)
			}
			if !errors.Is(err, errRoleRead) {
				t.Fatalf("start: %v", err)
			}
			if *update {
				err := os.WriteFile(golden, []byte(got), 0o600)
				if err != nil {
					t.Fatalf("write %s: %s", golden, err)
				}
			}

			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("read %s: %s", golden, err)
			}
			wantLines, gotLines := strings.Split(string(want), "\n"), strings.Split(got, "\n")
			for i, line := range wantLines {
				if i == len(gotLines) || gotLines[i] != line {
					t.Fatalf("the prompt differs from %s at line %d: want %q", golden, i+1, line)
				}
			}
			if len(gotLines) > len(wantLines) {
				t.Fatalf("the prompt has more lines than %s: %q", golden, gotLines[len(wantLines):])
			}
		})
	}
}
