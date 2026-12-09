package agentprefix_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/agentprefix"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

func TestWrapPutsThePrefixInFrontOfTheCommand(t *testing.T) {
	for _, c := range []struct {
		name  string
		words []string
		want  []string
	}{
		{"empty prefix", nil, []string{"sfy", "run", "x"}},
		{"plain program", []string{"nice", "-n", "10"}, []string{"nice", "-n", "10", "sfy", "run", "x"}},
		{"home folder", []string{"~/bin/p", "~/a"}, []string{"/home/u/bin/p", "~/a", "sfy", "run", "x"}},
	} {
		words := append([]string(nil), c.words...)
		argv := []string{"sfy", "run", "x"}

		got := agentprefix.New(words, "/home/u").Wrap(argv)

		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
		if !reflect.DeepEqual(words, c.words) || !reflect.DeepEqual(argv, []string{"sfy", "run", "x"}) {
			t.Errorf("%s: the input changed to %q and %q", c.name, words, argv)
		}
	}
}

func TestProbePassesForAPrefixThatExecsTheCommand(t *testing.T) {
	for _, words := range [][]string{nil, {"/usr/bin/env"}} {
		if err := agentprefix.New(words, "/home/u").Probe(context.Background()); err != nil {
			t.Errorf("%q: %v", words, err)
		}
	}
}

// script writes an executable shell script with body and returns its path.
func script(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "prefix")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestProbeFailsForABrokenPrefix(t *testing.T) {
	for _, c := range []struct {
		name    string
		program string
		// wantText is a part of the error's text.
		wantText string
	}{
		{"missing program", filepath.Join(t.TempDir(), "missing"), "agent_prefix cannot run a command"},
		{"failing program", script(t, "echo no bus here >&2\nexit 1"), "no bus here"},
		{"forking program", script(t, "\"$@\"\nexit 0"), "did not keep the process id"},
	} {
		err := agentprefix.New([]string{c.program}, "/home/u").Probe(context.Background())

		var bad *session.PreflightError
		if !errors.As(err, &bad) || bad.Cause != session.CausePrefixFailed {
			t.Errorf("%s: got %v, want a PreflightError with CausePrefixFailed", c.name, err)
			continue
		}
		if !strings.Contains(bad.Msg, c.wantText) {
			t.Errorf("%s: message %q, want it to hold %q", c.name, bad.Msg, c.wantText)
		}
	}
}

// A stopped sfy is not a broken prefix, so its error must not escalate a task.
func TestProbeReturnsTheErrorOfAStoppedContext(t *testing.T) {
	stopped, cancel := context.WithCancel(context.Background())
	cancel()

	err := agentprefix.New([]string{"/usr/bin/env"}, "/home/u").Probe(stopped)

	var bad *session.PreflightError
	if !errors.Is(err, context.Canceled) || errors.As(err, &bad) {
		t.Fatalf("got %v, want context.Canceled and no PreflightError", err)
	}
}
