package hostsocket_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/JacobJNilsson/simple-factory/internal/hostsocket"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
)

// tmuxName is the name that tmux gives its socket folder for this user.
var tmuxName = fmt.Sprintf("tmux-%d", os.Getuid())

func TestPathsNamesEveryTmuxFolderOnce(t *testing.T) {
	dir := t.TempDir()
	custom := filepath.Join(dir, tmuxName)
	fallback := filepath.Join("/tmp", tmuxName)
	for _, tc := range []struct {
		name, tmux, sfy string
		want            []string
	}{
		{name: "neither variable set", want: []string{fallback}},
		{name: "only SFY_TMUX_TMPDIR set", sfy: dir, want: []string{custom, fallback}},
		{name: "both set to the same folder", tmux: dir, sfy: dir, want: []string{custom, fallback}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TMUX_TMPDIR", tc.tmux)
			t.Setenv(protocol.TmuxTempDirEnv, tc.sfy)

			_, sockets, err := hostsocket.Paths("")
			if err != nil {
				t.Fatalf("Paths: %s", err)
			}

			got := slices.DeleteFunc(sockets, func(p string) bool { return filepath.Base(p) != tmuxName })
			if !slices.Equal(got, tc.want) {
				t.Errorf("tmux folders %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPathsNamesTheSocketOfTMUXOnlyOutsideTheTmuxFolders(t *testing.T) {
	root := t.TempDir()
	tmux, sfy, outside := filepath.Join(root, "tmux"), filepath.Join(root, "sfy"), filepath.Join(root, "outside")
	// A folder must exist for Paths to see that a socket lies in it, and tmux makes the one in /tmp the same way.
	for _, dir := range []string{filepath.Join(tmux, tmuxName), filepath.Join(sfy, tmuxName), filepath.Join("/tmp", tmuxName), outside} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("MkdirAll: %s", err)
		}
	}
	for _, tc := range []struct {
		name, folder string
		listed       bool
	}{
		{name: "folder of TMUX_TMPDIR", folder: filepath.Join(tmux, tmuxName)},
		{name: "folder of SFY_TMUX_TMPDIR", folder: filepath.Join(sfy, tmuxName)},
		{name: "folder in /tmp", folder: filepath.Join("/tmp", tmuxName)},
		{name: "another folder", folder: outside, listed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			socket := filepath.Join(tc.folder, "named")
			t.Setenv("TMUX_TMPDIR", tmux)
			t.Setenv(protocol.TmuxTempDirEnv, sfy)
			t.Setenv("TMUX", socket+",1,0")

			_, sockets, err := hostsocket.Paths("")
			if err != nil {
				t.Fatalf("Paths: %s", err)
			}

			if listed := slices.Contains(sockets, socket); listed != tc.listed {
				t.Errorf("socket listed = %t, want %t: %v", listed, tc.listed, sockets)
			}
		})
	}
}
