// Package codex builds Codex sessions that run inside Codex's own Linux sandbox.
// Each session gets its whole config as -c flags, which win over the config files of the user.
package codex

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/JacobJNilsson/simple-factory/internal/arrival"
	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/hostsocket"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/provider"
	"github.com/JacobJNilsson/simple-factory/internal/session"
)

// profile is the name of the permission profile of a session.
const profile = "sfy"

// socketFolders hold sockets that give a command control of the machine outside its sandbox.
// A session is denied these whole folders, besides the places that hostsocket.Paths names, so a socket that appears there later stays hidden.
var socketFolders = []string{
	"/tmp", "/run/user", "/run/docker", "/run/containerd", "/run/podman", "/run/dbus",
	"~/.docker/run", "~/.docker/desktop",
}

// table is a TOML table.
type table map[string]any

type adapter struct {
	cfg  config.Config
	home string
	goos string
}

// New returns the adapter for Codex of the factory in home.
// CONTRACT: the harness registry takes each adapter as a provider.Provider.
func New(cfg config.Config, home string) provider.Provider {
	return adapter{cfg: cfg, home: home, goos: runtime.GOOS}
}

// Command returns the command that starts codex for a worker or a reviewer.
func (a adapter) Command(s provider.Session) (provider.Command, error) {
	spec := s.Spec
	if (spec.Kind != "worker" && spec.Kind != "reviewer") || spec.TaskFile == "" || s.TempDir == "" {
		return provider.Command{}, fmt.Errorf("codex: %s is no worker or reviewer with a task file and a temporary folder", spec.Name)
	}
	if spec.Resume {
		return provider.Command{}, fmt.Errorf("codex: cannot resume the conversation of %s", spec.Name)
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return provider.Command{}, fmt.Errorf("codex: %w", err)
	}
	codexHome := cmp.Or(configuredHome(), filepath.Join(userHome, ".codex"))
	filesystem, err := a.filesystem(spec, s.TempDir, userHome, codexHome)
	if err != nil {
		return provider.Command{}, fmt.Errorf("codex: %w", err)
	}
	// Codex then loads no hooks or config of the repo. It looks up the working folder before the repo folder.
	untrusted := table{"trust_level": "untrusted"}
	argv := []string{"codex"}
	if spec.Model != "" {
		argv = append(argv, "-m", spec.Model)
	}
	for _, c := range []struct {
		key   string
		value any
	}{
		{"approval_policy", "never"},
		{"default_permissions", profile},
		{"permissions", table{profile: table{"filesystem": filesystem, "network": table{"enabled": true}}}},
		{"projects", table{spec.Dir: untrusted, spec.TrustDir: untrusted}},
		{"hooks", denyHooks()},
		{"developer_instructions", s.Role},
	} {
		argv = append(argv, "-c", c.key+"="+tomlValue(c.value))
	}
	return provider.Command{
		Argv: append(argv, "--", spec.Prompt),
		// The session uses the folder whose login file the profile denies, also when the env file names another.
		Env:          []string{"TMPDIR=" + s.TempDir, "CODEX_HOME=" + codexHome},
		Drop:         []string{"SSH_AUTH_SOCK"},
		ReportSocket: true,
	}, nil
}

// filesystem returns the access of each path in the profile, which is "read", "write" or "deny".
// The most specific path wins. On Linux, only a write path opens a folder below a denied one.
func (a adapter) filesystem(spec session.Spec, tempDir, userHome, codexHome string) (table, error) {
	out := table{":root": "read"}
	set := func(access string, paths ...string) {
		for _, p := range paths {
			if rest, ok := strings.CutPrefix(p, "~/"); ok {
				p = filepath.Join(userHome, rest)
			}
			out[config.CanonicalPath(p)] = access
		}
	}
	write := a.cfg.AllowWrite
	if spec.AllowWrite != nil {
		write = *spec.AllowWrite
	}
	set("write", write...)
	// Codex skips a write path that does not exist.
	for _, p := range write {
		if rest, ok := strings.CutPrefix(p, "~/"); ok {
			p = filepath.Join(userHome, rest)
		}
		if err := os.MkdirAll(p, 0o755); err != nil {
			return nil, err
		}
	}
	set("write", append([]string{spec.Dir, tempDir}, spec.GitWrite...)...)
	for _, p := range spec.Protected {
		if !filepath.IsAbs(p) && !strings.HasPrefix(p, "~/") {
			p = filepath.Join(spec.Dir, p)
		}
		set("read", p)
	}
	if len(spec.GitWrite) > 0 {
		// The first folder is the worktree's git folder, and these files in it choose the config and hooks that git runs.
		gitDir := spec.GitWrite[0]
		set("read", filepath.Join(gitDir, "commondir"), filepath.Join(gitDir, "gitdir"), filepath.Join(gitDir, "config.worktree"))
	}
	deny, err := a.denied(spec, userHome)
	if err != nil {
		return nil, err
	}
	set("deny", append(deny, filepath.Join(codexHome, "auth.json"))...)
	return out, nil
}

// denied returns the paths that a session may not read, write or connect to.
func (a adapter) denied(spec session.Spec, userHome string) ([]string, error) {
	runtimes, sockets, err := hostsocket.Paths(userHome)
	if err != nil {
		return nil, err
	}
	// The session's factory may lie outside the folders that hostsocket.Paths searches.
	// A request with no token on the socket of a factory counts as the operator.
	out := append(config.HiddenFolders(userHome),
		filepath.Join(a.home, "sessions"), filepath.Join(a.home, config.PrivateFolder),
		filepath.Join(a.home, config.SocketName))
	out = append(out, runtimes...)
	out = append(out, sockets...)
	others, err := a.otherFactories(userHome)
	if err != nil {
		return nil, err
	}
	out = append(out, others...)
	out = append(out, socketFolders...)
	for _, dir := range []string{os.Getenv("TMUX_TMPDIR"), os.Getenv(protocol.TmuxTempDirEnv)} {
		if dir != "" {
			out = append(out, dir)
		}
	}
	if socket := os.Getenv("SSH_AUTH_SOCK"); socket != "" {
		dir := filepath.Dir(socket)
		// A socket directly in a folder above the home folder is denied by itself.
		if within(userHome, dir) {
			dir = socket
		}
		out = append(out, dir)
	}
	if spec.DenyRead != nil {
		return append(out, *spec.DenyRead...), nil
	}
	return append(out, a.cfg.DenyRead...), nil
}

// otherFactories returns the paths that hold the files of the other factories of the user.
func (a adapter) otherFactories(userHome string) ([]string, error) {
	factories, err := config.FactoryFolders(userHome)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, f := range factories {
		if !within(a.home, f) {
			out = append(out, f)
			continue
		}
		if f == a.home {
			continue
		}
		// The folder of the default factory holds the session's own factory, so the profile denies its other entries one by one.
		entries, err := os.ReadDir(f)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			// A link would deny its target, which may hold the files of the session.
			if p := filepath.Join(f, e.Name()); e.Type()&os.ModeSymlink == 0 && !within(a.home, p) {
				out = append(out, p)
			}
		}
	}
	return out, nil
}

// configuredHome returns the CODEX_HOME of the shell that started sfy, or "" for none.
func configuredHome() string {
	return cmp.Or(os.Getenv("CODEX_HOME"), os.Getenv(protocol.CodexHomeEnv))
}

// within reports whether path is dir or lies below it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

const (
	// denyCommand is the PermissionRequest hook. It denies every request, and it needs no sfy process.
	denyCommand = `echo '{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"deny","message":"Nobody answers a permission prompt in this session."}}}'`
	// hookTimeout is in seconds. It is part of the hook's trust hash.
	hookTimeout = 10
	// hookKey is the name that Codex gives the first PermissionRequest hook of the -c flags.
	hookKey = "/<session-flags>/config.toml:permission_request:0:0"
)

// denyHooks returns the hooks table with the deny hook and its trust, so Codex runs it without a review by a person.
// The trust is the SHA-256 of the hook as compact JSON with sorted keys. It covers this hook alone.
func denyHooks() table {
	hooks := []any{table{"type": "command", "command": denyCommand, "timeout": hookTimeout}}
	identity := jsonText(table{
		"event_name": "permission_request",
		"hooks":      []any{table{"type": "command", "command": denyCommand, "timeout": hookTimeout, "async": false}},
	})
	return table{
		"PermissionRequest": []any{table{"hooks": hooks}},
		"state":             table{hookKey: table{"trusted_hash": fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(identity)))}},
	}
}

// tomlValue writes v as a TOML value on one line. It takes strings, numbers, booleans, lists and tables.
// CONTRACT: the value of a -c flag is any TOML value.
func tomlValue(v any) string {
	switch v := v.(type) {
	case table:
		var fields []string
		for _, k := range slices.Sorted(maps.Keys(v)) {
			fields = append(fields, jsonText(k)+"="+tomlValue(v[k]))
		}
		return "{" + strings.Join(fields, ",") + "}"
	case []any:
		items := make([]string, len(v))
		for i, item := range v {
			items[i] = tomlValue(item)
		}
		return "[" + strings.Join(items, ",") + "]"
	}
	return jsonText(v)
}

// jsonText encodes a value of tomlValue as JSON, whose strings and numbers TOML reads too.
// CONTRACT: json.Encoder.Encode takes any.
func jsonText(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	// Such a value always encodes.
	_ = enc.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}

// Rules fills no slot, so the built-in prompts keep their neutral lines.
func (adapter) Rules(string) map[string]string { return nil }

// Resumes is false, because the adapter records no conversation.
func (adapter) Resumes(session.Spec) bool { return false }

// Ready is false, because no hook proves a start.
func (adapter) Ready(string) bool { return false }

// Deliver delivers nothing, so the core types the text.
func (adapter) Deliver(string, string, string) (bool, error) { return false, nil }

// DeliverNote delivers nothing, so the core types the note.
func (adapter) DeliverNote(string, string, string) (bool, error) { return false, nil }

// Stuck is false, because Deliver takes no text.
func (adapter) Stuck(string) bool { return false }

// Pending is false, because Deliver takes no text.
func (adapter) Pending(string) bool { return false }

// CanTell is false, because the adapter reads no transcript of Codex.
func (adapter) CanTell(string) (bool, string) {
	return false, "sfy cannot read what reaches a Codex session"
}

// Signs returns CannotTell for each id.
func (adapter) Signs(_ string, ids []string) []arrival.Sign {
	return make([]arrival.Sign, len(ids))
}

// Drain returns no text, because Deliver takes none.
func (adapter) Drain(string) (string, error) { return "", nil }

// TrustWarning is empty, because a session never trusts its folder.
func (adapter) TrustWarning(string) string { return "" }

// Trust changes nothing, because a session never trusts its folder.
func (adapter) Trust(string) error { return nil }

// RefusedCommand is false, because only the lead takes slash commands.
func (adapter) RefusedCommand(string) bool { return false }
