package loginpath

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// runLoginCommand runs the command that Entries passes as the fourth argument, with the PATH that the test sets in FAKE_LOGIN_PATH.
const runLoginCommand = `PATH="$FAKE_LOGIN_PATH" /bin/sh -c "$4"` + "\n"

// fakeShell writes a /bin/sh script with body as a login shell and returns its path.
func fakeShell(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fakesh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// fakeEnviron returns an environment with the fake shell as SHELL, a fresh HOME and loginPath as the shell's PATH.
func fakeEnviron(t *testing.T, sh, loginPath string) []string {
	t.Helper()
	return []string{"SHELL=" + sh, "HOME=" + t.TempDir(), "PATH=/usr/bin:/bin", "FAKE_LOGIN_PATH=" + loginPath}
}

func TestEntriesReturnsTheLoginShellPath(t *testing.T) {
	tests := []struct {
		name      string
		body      string
		loginPath string
		want      []string
	}{
		{"text around the command", "echo banner\n" + runLoginCommand + "echo goodbye\n", "/opt/a:/usr/bin", []string{"/opt/a", "/usr/bin"}},
		{"empty, relative and repeated entries", runLoginCommand, "/opt/a::rel:./x:/opt/a:/opt/b", []string{"/opt/a", "/opt/b"}},
		{"stdin at end of file", "if read x; then exit 65; fi\n" + runLoginCommand, "/opt/a", []string{"/opt/a"}},
		{"only the markers", runLoginCommand, "", []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			environ := fakeEnviron(t, fakeShell(t, tt.body), tt.loginPath)

			got, err := Entries(context.Background(), environ)
			if err != nil {
				t.Fatal(err)
			}

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Entries = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestEntriesRunsALoginShellFromTheHomeFolder(t *testing.T) {
	record := filepath.Join(t.TempDir(), "record")
	sh := fakeShell(t, `pwd -P > "$FAKE_RECORD"`+"\n"+`echo "$1 $2 $3" >> "$FAKE_RECORD"`+"\n"+runLoginCommand)
	environ := append(fakeEnviron(t, sh, "/opt/a"), "FAKE_RECORD="+record)
	home, err := filepath.EvalSymlinks(lookup(environ, "HOME"))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := Entries(context.Background(), environ); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	if want := home + "\n-l -i -c\n"; string(got) != want {
		t.Errorf("record = %q, want %q", got, want)
	}
}

func TestEntriesStopsTheShellAtTheDeadline(t *testing.T) {
	environ := fakeEnviron(t, fakeShell(t, "exec sleep 30\n"), "/opt/a")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	begin := time.Now()

	_, err := Entries(ctx, environ)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want one that wraps context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(begin); elapsed > 2*time.Second {
		t.Errorf("Entries returned after %s, want at most 2s", elapsed)
	}
}

func TestEntriesFailsWhenTheShellExitsNonZero(t *testing.T) {
	_, err := Entries(context.Background(), fakeEnviron(t, fakeShell(t, "exit 3\n"), "/opt/a"))

	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 3 {
		t.Errorf("err = %v, want one that wraps *exec.ExitError with code 3", err)
	}
}

func TestEntriesFailsWhenTheShellPrintsNoMarkers(t *testing.T) {
	_, err := Entries(context.Background(), fakeEnviron(t, fakeShell(t, "echo /opt/a\n"), "/opt/a"))

	if !errors.Is(err, ErrNoMarkers) {
		t.Errorf("err = %v, want ErrNoMarkers", err)
	}
}

func TestShellPrefersAnAbsoluteShellVariable(t *testing.T) {
	tests := []struct {
		name    string
		environ []string
		account func() (string, error)
		want    string
		wantErr error
	}{
		{"absolute SHELL", []string{"SHELL=/bin/fake"}, func() (string, error) { return "", errors.New("account called") }, "/bin/fake", nil},
		{"empty SHELL", []string{"SHELL="}, func() (string, error) { return "/bin/zsh", nil }, "/bin/zsh", nil},
		{"relative SHELL", []string{"SHELL=zsh"}, func() (string, error) { return "/bin/zsh", nil }, "/bin/zsh", nil},
		{"no shell anywhere", []string{}, func() (string, error) { return "", ErrNoShell }, "", ErrNoShell},
		{"relative account shell", []string{}, func() (string, error) { return "zsh", nil }, "", ErrNoShell},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := shell(tt.environ, tt.account)

			if got != tt.want || !errors.Is(err, tt.wantErr) {
				t.Errorf("shell = %q, %v, want %q, %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestPasswdShellReadsTheNamedUsersShell(t *testing.T) {
	passwd := "# local accounts\nroot:x:0:0:root:/root:/bin/bash\nada:x:1000:1000:Ada:/home/ada:/usr/bin/zsh\n"
	tests := []struct {
		name    string
		user    string
		want    string
		wantErr error
	}{
		{"root", "root", "/bin/bash", nil},
		{"ada", "ada", "/usr/bin/zsh", nil},
		{"missing user", "bob", "", ErrNoShell},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := passwdShell(strings.NewReader(passwd), tt.user)

			if got != tt.want || !errors.Is(err, tt.wantErr) {
				t.Errorf("passwdShell = %q, %v, want %q, %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestDsclShellReadsTheUserShellLine(t *testing.T) {
	tests := []struct {
		name    string
		out     string
		want    string
		wantErr error
	}{
		{"UserShell line", "UserShell: /bin/zsh\n", "/bin/zsh", nil},
		{"no UserShell line", "No such key: UserShell\n", "", ErrNoShell},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := dsclShell(tt.out)

			if got != tt.want || !errors.Is(err, tt.wantErr) {
				t.Errorf("dsclShell = %q, %v, want %q, %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestCommandJoinsTheFishPathList(t *testing.T) {
	tests := []struct {
		shell string
		want  string
	}{
		{"/usr/bin/fish", "printf '%s%s%s' 'S' (string join : $PATH) 'E'"},
		{"/bin/bash", `printf '%s%s%s' 'S' "$PATH" 'E'`},
	}
	for _, tt := range tests {
		t.Run(tt.shell, func(t *testing.T) {
			if got := command(tt.shell, "S", "E"); got != tt.want {
				t.Errorf("command = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMergeAppendsTheEntriesThatPathLacks(t *testing.T) {
	tests := []struct {
		name  string
		path  string
		extra []string
		want  string
	}{
		{"both", "/a:/b", []string{"/b", "/c", "/a", "/d"}, "/a:/b:/c:/d"},
		{"empty caller PATH", "", []string{"/c", "/d"}, "/c:/d"},
		{"empty login PATH", "/a:/b", nil, "/a:/b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Merge(tt.path, tt.extra); got != tt.want {
				t.Errorf("Merge = %q, want %q", got, tt.want)
			}
		})
	}
}
