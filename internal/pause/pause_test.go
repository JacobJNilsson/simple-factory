package pause_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-factory/internal/pause"
)

func TestReadReturnsThePauseThatApplies(t *testing.T) {
	since := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name, file string
		paused     bool
		by         string
	}{
		{name: "own file", file: `{"since":"2026-11-15T12:00:00Z","by":"lead"}`, paused: true, by: pause.Lead},
		{name: "broken file", file: "{", paused: true, by: pause.Operator},
		{name: "unknown caller", file: `{"since":"2026-11-15T12:00:00Z","by":"x"}`, paused: true, by: pause.Operator},
		{name: "none"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			if tc.file != "" {
				path := filepath.Join(home, pause.File)
				if err := os.WriteFile(path, []byte(tc.file), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(path, since, since); err != nil {
					t.Fatal(err)
				}
			}

			got, paused := pause.ReadOwn(home)

			if paused != tc.paused || got.By != tc.by || paused && !got.Since.Equal(since) {
				t.Errorf("Read = %+v, %t, want by %q since %s, %t", got, paused, tc.by, since, tc.paused)
			}
		})
	}
}

func TestWriteKeepsTheStartAndNeverLowersTheOperator(t *testing.T) {
	home := t.TempDir()
	first := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	steps := []struct{ by, want string }{{pause.Lead, pause.Lead}, {pause.Operator, pause.Operator}, {pause.Lead, pause.Operator}}
	for i, step := range steps {
		got, err := pause.Write(home, pause.Pause{Since: first.Add(time.Duration(i) * time.Hour), By: step.by})
		if err != nil {
			t.Fatal(err)
		}
		read, _ := pause.ReadOwn(home)
		if got.By != step.want || read.By != step.want || !read.Since.Equal(first) {
			t.Fatalf("step %d: Write = %+v and Read = %+v, want by %s since %s", i, got, read, step.want, first)
		}
	}
	if err := pause.Remove(home); err != nil {
		t.Fatal(err)
	}
	if err := pause.Remove(home); err != nil {
		t.Fatalf("a second removal fails: %v", err)
	}
	if _, paused := pause.ReadOwn(home); paused {
		t.Error("the factory is still paused")
	}
}

func TestReadCombinesTheFileOfOneFactoryAndOfAll(t *testing.T) {
	const own = `{"since":"2026-11-15T12:00:00Z","by":"operator"}`
	const lead = `{"since":"2026-11-15T12:00:00Z","by":"lead","factory":"web"}`
	const all = `{"since":"2026-11-15T12:00:00Z","by":"operator","except":["api"]}`
	tests := []struct {
		name, own, all, factory, who string
	}{
		{name: "all", all: all, factory: "web", who: "operator"},
		{name: "excepted", all: all, factory: "api"},
		{name: "excepted with its own file", own: lead, all: all, factory: "api", who: "the lead of factory web"},
		{name: "the operator of all wins over a lead", own: lead, all: all, factory: "web", who: "operator"},
		{name: "own file", own: own, factory: "web", who: "operator"},
		{name: "broken file of all", all: "{", factory: "api", who: "operator"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			user, home := t.TempDir(), t.TempDir()
			if err := os.Mkdir(filepath.Join(user, ".sfy"), 0o700); err != nil {
				t.Fatal(err)
			}
			for path, text := range map[string]string{filepath.Join(home, pause.File): tc.own, filepath.Join(user, ".sfy", pause.AllFile): tc.all} {
				if text == "" {
					continue
				}
				if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			got, paused := pause.Read(home, user, tc.factory)

			if paused != (tc.who != "") || got.Who() != tc.who {
				t.Errorf("Read = %+v, %t, want %q", got, paused, tc.who)
			}
		})
	}
}

func TestWriteCreatesNoFactoryFolder(t *testing.T) {
	home := filepath.Join(t.TempDir(), "none")

	_, err := pause.Write(home, pause.Pause{Since: time.Now(), By: pause.Operator})

	if _, statErr := os.Stat(home); err == nil || statErr == nil {
		t.Errorf("Write = %v and the folder exists: %t", err, statErr == nil)
	}
}
