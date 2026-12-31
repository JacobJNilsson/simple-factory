package up

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/identity"
	"github.com/JacobJNilsson/simple-factory/internal/pause"
	"github.com/JacobJNilsson/simple-factory/internal/process"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/server"
	"github.com/JacobJNilsson/simple-factory/internal/sessiontmp"
	"github.com/JacobJNilsson/simple-factory/internal/store"
)

// longHome returns a home whose socket path is over every platform limit.
func longHome(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), strings.Repeat("a", 120))
}

func TestServeWritesAFatalStartupErrorToTheLog(t *testing.T) {
	home := longHome(t)
	env := func(k string) string {
		if k == "SFY_HOME" {
			return home
		}
		return ""
	}

	err := Serve(context.Background(), env, &bytes.Buffer{}, "")

	var perr *socketPathError
	if !errors.As(err, &perr) {
		t.Fatalf("got %v", err)
	}
	log, rerr := os.ReadFile(filepath.Join(home, logName))
	if rerr != nil || len(log) == 0 {
		t.Fatalf("log %q, %v", log, rerr)
	}
}

func TestUpRefusesALongSocketPathBeforeItStartsAnything(t *testing.T) {
	home := longHome(t)
	env := func(k string) string {
		if k == "SFY_HOME" {
			return home
		}
		return ""
	}

	err := Command(nil, env, &bytes.Buffer{}, io.Discard, Mode{})

	var perr *socketPathError
	if !errors.As(err, &perr) || perr.max != server.SocketPathLimit()-1 {
		t.Fatalf("got %v", err)
	}
	if _, serr := os.Stat(home); serr == nil {
		t.Fatal("up created the home before it checked the path")
	}
}

func TestSessionHarnessesNamesEachHarnessOfTheDefaultProcessOnce(t *testing.T) {
	got := sessionHarnesses(process.Default())

	if want := []string{"claude"}; !slices.Equal(got, want) {
		t.Fatalf("harnesses %q, want %q", got, want)
	}
}

func TestCheckerHidesThePrivateFolderOfEveryFactoryAndTheTempRoot(t *testing.T) {
	userHome := t.TempDir()
	other := filepath.Join(config.FactoriesDir(userHome), "other")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	p := parts{home: home, cfg: config.Config{DenyRead: []string{"~/.ssh"}}}

	r := checker(context.Background(), p, userHome)

	for _, want := range []string{
		filepath.Join(home, "private"),
		filepath.Join(userHome, ".sfy", "private"),
		filepath.Join(other, "private"),
		filepath.Join(userHome, ".sfy", "tmp"),
	} {
		if !slices.Contains(r.Hidden, want) || !slices.Contains(r.Sandbox.DenyRead, want) {
			t.Errorf("checker hides %v and denies %v, want both to hold %s", r.Hidden, r.Sandbox.DenyRead, want)
		}
	}
}

func TestCheckerHidesTheSocketOfAFactoryMadeAfterTheStart(t *testing.T) {
	userHome := t.TempDir()
	r := checker(context.Background(), parts{home: t.TempDir()}, userHome)
	later := filepath.Join(config.FactoriesDir(userHome), "later")
	if err := os.MkdirAll(later, 0o700); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(later, "sfy.sock")
	if err := os.WriteFile(sock, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	argv, err := r.Sandbox.Wrap("linux", t.TempDir(), t.TempDir(), []string{"true"})

	if err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(sock)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(argv, " "), "--ro-bind /dev/null "+resolved) {
		t.Errorf("argv does not mask %s: %v", resolved, argv)
	}
}

func TestEnsureFolderLeavesAFolderThatOnlyTheUserCanOpen(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(t *testing.T, dir string)
		wantErr bool
	}{
		{name: "missing", prepare: func(*testing.T, string) {}},
		{name: "wide mode", prepare: func(t *testing.T, dir string) {
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "file", wantErr: true, prepare: func(t *testing.T, dir string) {
			if err := os.WriteFile(dir, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "link to a folder", wantErr: true, prepare: func(t *testing.T, dir string) {
			if err := os.Symlink(t.TempDir(), dir); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			dir := filepath.Join(home, "private")
			tt.prepare(t, dir)

			err := ensureFolder(dir)

			var perr *ownFolderError
			if tt.wantErr {
				if !errors.As(err, &perr) {
					t.Fatalf("ensureFolder = %v, want an ownFolderError", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			st, err := os.Lstat(dir)
			if err != nil {
				t.Fatal(err)
			}
			if !st.IsDir() || st.Mode().Perm() != 0o700 {
				t.Errorf("private folder mode = %v, want a folder with mode 0700", st.Mode())
			}
		})
	}
}

func TestServeStopsWhenItsOwnFolderIsALink(t *testing.T) {
	for _, name := range []string{"private", "git"} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			if err := os.Symlink(t.TempDir(), filepath.Join(home, name)); err != nil {
				t.Fatal(err)
			}
			env := func(k string) string {
				if k == "SFY_HOME" {
					return home
				}
				return ""
			}

			err := Serve(context.Background(), env, &bytes.Buffer{}, "")

			var perr *ownFolderError
			if !errors.As(err, &perr) {
				t.Fatalf("Serve = %v, want an ownFolderError", err)
			}
			if _, serr := os.Stat(socket(home)); serr == nil {
				t.Error("Serve opened the socket")
			}
		})
	}
}

func TestClearGitFolderRemovesWhatAnEarlierProcessLeft(t *testing.T) {
	home := t.TempDir()
	old := filepath.Join(home, "git", "old", "file")
	if err := os.MkdirAll(filepath.Dir(old), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	err := clearGitFolder(home)

	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(home, "git"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("git folder holds %v, %v, want no entries", entries, err)
	}
}

func TestCheckSocketPathAllowsOneByteUnderTheLimit(t *testing.T) {
	limit := server.SocketPathLimit()

	if err := checkSocketPath(strings.Repeat("a", limit-1)); err != nil {
		t.Fatal(err)
	}
	if err := checkSocketPath(strings.Repeat("a", limit)); err == nil {
		t.Fatal("a path at the limit must fail")
	}
}

func TestServeSharesNoFileThatAWorkerMayNotRead(t *testing.T) {
	// A short folder keeps the socket path within the system limit.
	home, err := os.MkdirTemp("", "fs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	userHome, denied := t.TempDir(), t.TempDir()
	writeTestFile(t, filepath.Join(home, "config.toml"), fmt.Sprintf("deny_read = [%q]\n", denied)+multiplexerConfig(home, "stopped"))
	env := func(k string) string { return map[string]string{"HOME": userHome, "SFY_HOME": home}[k] }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, env, io.Discard, "") }()
	t.Cleanup(func() {
		cancel()
		waitExited(t, done)
	})
	waitAnswering(t, socket(home))
	file := "# Title\n\n## Description\n\nDo it.\n\n## Goal\n\nDone.\n"
	ans, err := server.Call(socket(home), protocol.Request{Command: "task new", Body: file})
	if err != nil || !ans.OK {
		t.Fatalf("answer %+v, %v", ans, err)
	}
	// The other factory appears only after the start.
	later := filepath.Join(userHome, ".sfy", "factories", "later", "private", "notes.md")
	writeTestFile(t, later, "secret")
	listed := filepath.Join(denied, "key.md")
	writeTestFile(t, listed, "secret")
	page := filepath.Join(home, "private", "pages", "page.html")
	writeTestFile(t, page, "secret")
	token, err := identity.Folder{Home: home}.Issue("lead")
	if err != nil {
		t.Fatal(err)
	}

	lead := protocol.Caller{Agent: "lead", Token: token}
	ans, err = server.Call(socket(home), protocol.Request{Caller: lead, Command: "task share", Args: []string{ans.Text, later, listed, page}})
	if err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{later, listed, page} {
		if !strings.Contains(ans.Error, path+": workers may not read ") {
			t.Errorf("answer %+v does not refuse %s", ans, path)
		}
	}
}

func TestServeRemovesAtItsStartTheFoldersOfSessionsWithoutATask(t *testing.T) {
	// A short folder keeps the socket path within the system limit.
	home, err := os.MkdirTemp("", "ft")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	userHome := t.TempDir()
	writeTestFile(t, filepath.Join(home, "config.toml"), multiplexerConfig(home, "stopped"))
	dir, err := sessiontmp.Folders{Home: home, Root: config.TempRoot(userHome)}.For("worker-t9")
	if err != nil {
		t.Fatalf("For: %s", err)
	}
	writeTestFile(t, filepath.Join(dir, "file"), "")
	leftBehind := filepath.Join(config.TempRoot(userHome), "crashed.old")
	writeTestFile(t, filepath.Join(leftBehind, "file"), "")
	env := func(k string) string { return map[string]string{"HOME": userHome, "SFY_HOME": home}[k] }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, env, io.Discard, "") }()
	t.Cleanup(func() {
		cancel()
		waitExited(t, done)
	})
	waitAnswering(t, socket(home))

	_, err = os.Stat(dir)

	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Stat of the folder of a session without a task gave %v, want that it is gone", err)
	}
	// The deletion runs in the background, so it may end after the first answer.
	for _, file := range []string{filepath.Join(dir+".old", "file"), filepath.Join(leftBehind, "file")} {
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			_, err := os.Stat(file)
			if errors.Is(err, fs.ErrNotExist) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("Stat of %s gave %v, want that it is gone", file, err)
			}
		}
	}
}

// sfy pause takes a process that refuses the probe for one that reads no pause of all factories.
func TestServeReadsThePauseOfAllFactoriesAndTheRightToPauseOthers(t *testing.T) {
	// A short folder keeps the socket path within the system limit.
	home, err := os.MkdirTemp("", "fp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	userHome := t.TempDir()
	writeTestFile(t, filepath.Join(home, "config.toml"), multiplexerConfig(home, "stopped"))
	_, err = pause.WriteAll(userHome, pause.Pause{Since: time.Now(), By: pause.Operator})
	if err := errors.Join(err, pause.SetMayPauseOthers(home, true)); err != nil {
		t.Fatal(err)
	}
	env := func(k string) string { return map[string]string{"HOME": userHome, "SFY_HOME": home}[k] }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, env, io.Discard, "") }()
	t.Cleanup(func() {
		cancel()
		waitExited(t, done)
	})
	waitAnswering(t, socket(home))

	status, statusErr := server.Call(socket(home), protocol.Request{Command: "status"})
	probe, probeErr := server.Call(socket(home), protocol.Request{Command: protocol.PauseProbeCommand})

	if err := errors.Join(statusErr, probeErr); err != nil || !probe.OK ||
		!strings.HasPrefix(status.Text, "Paused since ") || !strings.Contains(status.Text, "sfy pause --deny-others") {
		t.Errorf("status %+v, pause probe %+v, %v", status, probe, err)
	}
}

// A stop hands over the texts that are still held, also one that a killed process held.
func TestServeHandsTheHeldTextsToTheLeadWhenItStops(t *testing.T) {
	// A short folder keeps the socket path within the system limit.
	home, err := os.MkdirTemp("", "fh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	writeTestFile(t, filepath.Join(home, "config.toml"), multiplexerConfig(home, "stopped"))
	writeTestFile(t, filepath.Join(home, "sessions", "lead", "hooks-ready"), "")
	killed := store.Text{ID: "0000000000000000001-000001", To: "lead", Kind: "typed", Body: "Web: earlier", State: "held", Private: true}
	err = store.Files(home).SaveText(killed)
	if err != nil {
		t.Fatalf("SaveText: %s", err)
	}
	// The lead has a dialog open, so sfy holds the texts.
	err = store.Files(home).SetDialog("lead", true)
	if err != nil {
		t.Fatalf("SetDialog: %s", err)
	}
	env := func(k string) string { return map[string]string{"HOME": t.TempDir(), "SFY_HOME": home}[k] }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, env, io.Discard, "") }()
	waitAnswering(t, socket(home))
	ans, err := server.Call(socket(home), protocol.Request{Command: "lead type", Body: "Web: later"})
	if err != nil || !ans.OK {
		t.Fatalf("answer %+v, %v", ans, err)
	}

	cancel()

	waitExited(t, done)
	note, err := os.ReadFile(filepath.Join(home, "sessions", "lead", "note.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"Web: earlier", "Web: later"} {
		if want := "From operator:\n" + body + "\nEnd of the message from operator."; !strings.Contains(string(note), want) {
			t.Errorf("note file %q at the stop, want it to hold %q", note, want)
		}
	}
}
