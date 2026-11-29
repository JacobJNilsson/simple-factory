package main

import (
	"bytes"
	"strings"
	"testing"
)

// sfy lead status takes at most --ready, and only the operator and the lead may run it.
// The other sfy lead commands still go to the sfy process through cli.Run.

// statusCall names the lead status call that a case expects.
type statusCall int

const (
	noStatus statusCall = iota
	plainStatus
	readyStatus
)

func TestLeadStatusDispatch(t *testing.T) {
	cases := []struct {
		name       string
		args       []string
		agent      string
		wantCode   int
		wantCall   statusCall
		wantStderr string
	}{
		{"operator runs lead status", []string{"lead", "status"}, "", 0, plainStatus, ""},
		{"operator runs lead status --ready", []string{"lead", "status", "--ready"}, "", 0, readyStatus, ""},
		{"lead runs lead status", []string{"lead", "status"}, "lead", 0, plainStatus, ""},
		{"worker lead status is refused", []string{"lead", "status"}, "worker-t1", 1, noStatus, "may not run"},
		{"reviewer lead status --ready is refused", []string{"lead", "status", "--ready"}, "review-t1-1", 1, noStatus, "may not run"},
		{"lead status refuses another word", []string{"lead", "status", "x"}, "", 2, noStatus, "usage: sfy lead status [--ready]"},
		{"lead status refuses a repeated flag", []string{"lead", "status", "--ready", "--ready"}, "", 2, noStatus, "usage: sfy lead status [--ready]"},
		{"lead command reaches cli.Run", []string{"lead", "command"}, "", 2, noStatus, `wrong arguments for "lead command"`},
		{"lead interrupt reaches cli.Run", []string{"lead", "interrupt", "x"}, "", 2, noStatus, `wrong arguments for "lead interrupt"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errb bytes.Buffer
			called := noStatus
			a := app{
				getenv: func(k string) string { return map[string]string{"SFY_AGENT": tc.agent}[k] },
				stdout: &out,
				stderr: &errb,
				leadStatus: func(ready bool) error {
					called = plainStatus
					if ready {
						called = readyStatus
					}
					return nil
				},
			}

			code := a.run(tc.args)

			if code != tc.wantCode || called != tc.wantCall {
				t.Errorf("code %d call %d, want %d %d\nstderr: %s", code, called, tc.wantCode, tc.wantCall, errb.String())
			}
			if !strings.Contains(errb.String(), tc.wantStderr) {
				t.Errorf("stderr %q, want %q", errb.String(), tc.wantStderr)
			}
		})
	}
}
