package config

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// folderFile is the file in a factory folder that records the absolute path of its working folder.
const folderFile = "folder"

// namePrefixFile is the file in a factory folder that records its name prefix. A factory folder without it has an empty name prefix.
const namePrefixFile = "name-prefix"

// LabelFile is the file in a factory folder that holds its display label. The label never addresses the factory.
const LabelFile = "label"

// PreviousLabelFile holds the label from before the last change, and is empty when the factory had none then.
const PreviousLabelFile = LabelFile + ".previous"

// PrivateFolder is the folder in a factory folder that the sandbox of workers, reviewers and checks hides, so the lead can have files of its own.
const PrivateFolder = "private"

// PagesFolder is the folder in PrivateFolder for pages that only the operator reads, so the lead's settings deny it too.
const PagesFolder = "pages"

// SocketName is the file in a factory folder that is the socket of the factory's sfy process.
const SocketName = "sfy.sock"

// StateNames are the names that sfy owns in a factory folder. A factory repo's install must not write them.
var StateNames = []string{
	namePrefixFile, LabelFile, PreviousLabelFile, "tasks", "work", "repos", "git", "sessions", PrivateFolder, "inbox", "outbox", "next-id", "status.md", "status.json", "lead-prompt.md", "main-prompt.md", "definition.toml",
	"sfy.log", SocketName, "sfy.lock", "sfy.pid", "drop", "workers.lock", "slot-wait.json", "queue-note.json", "pause.json", "pause-noted", "pause-all.json", "pause-others", "restart-note",
}

// definitionNames are the names in a factory folder that say how sfy behaves.
var definitionNames = []string{"config.toml", "config.d", "prompts", skillsName, LocalLayer, BasesFile}

// skillsName is the folder in a layer that holds the skills of the factory's sessions.
const skillsName = "skills"

// Skill is a skill folder that a layer holds. Name is the folder's name, and Dir is its path in the layer.
type Skill struct{ Name, Dir string }

// Skills lists the skills of the layers, one for each name, in name order.
// A skill is a folder below skills/ of a layer that holds a SKILL.md. The nearest layer wins for a name, so layers go lowest first.
// It follows links, and a layer without a skills folder adds none.
func Skills(layers []string) ([]Skill, error) {
	byName := map[string]Skill{}
	for _, layer := range layers {
		dir := filepath.Join(layer, skillsName)
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			st, err := os.Stat(filepath.Join(dir, e.Name(), "SKILL.md"))
			if err == nil && st.Mode().IsRegular() {
				byName[e.Name()] = Skill{Name: e.Name(), Dir: filepath.Join(dir, e.Name())}
			}
		}
	}
	return slices.SortedFunc(maps.Values(byName), func(a, b Skill) int { return strings.Compare(a.Name, b.Name) }), nil
}

// FactoryFiles lists the names in the factory folder home that are neither state nor definition, such as a checks folder that a factory repo installed.
// It leaves out the folder file, the lead's notes.md, and the factories and tmp folders of the default factory.
func FactoryFiles(home, userHome string) ([]string, error) {
	entries, err := os.ReadDir(home)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	isDefault := filepath.Clean(home) == DefaultHome(userHome)
	var out []string
	for _, e := range entries {
		name := e.Name()
		if slices.Contains(StateNames, name) || slices.Contains(definitionNames, name) || name == folderFile || name == "notes.md" {
			continue
		}
		if isDefault && slices.Contains([]string{FactoriesDir(userHome), TempRoot(userHome)}, filepath.Join(home, name)) {
			continue
		}
		out = append(out, name)
	}
	return out, nil
}

// maxNameLength keeps the socket path of a factory within the system limit.
const maxNameLength = 32

// FactoriesDir returns the folder that holds the factory folders of the factories that sfy created.
func FactoriesDir(userHome string) string {
	return filepath.Join(userHome, ".sfy", "factories")
}

// DefaultHome returns the factory folder of the default factory, which is also the machine layer.
func DefaultHome(userHome string) string { return filepath.Join(userHome, ".sfy") }

// TempRoot returns the folder that holds the temporary folders of the sessions of every factory.
func TempRoot(userHome string) string { return filepath.Join(DefaultHome(userHome), "tmp") }

// defaultName is the name of the default factory, whose factory folder is DefaultHome.
const defaultName = "default"

// factoryAddress matches a factory name in an address. It holds no dot and no slash, so it never leaves the factories folder.
var factoryAddress = regexp.MustCompile(`^[a-z0-9-]+$`)

// FactoryHome returns the factory folder of the factory with the given name, as Describe names it.
// The name default gives DefaultHome. It reports false for a name that no factory folder on this machine has.
func FactoryHome(userHome, name string) (string, bool) {
	if name == defaultName {
		return DefaultHome(userHome), true
	}
	if !factoryAddress.MatchString(name) {
		return "", false
	}
	home := filepath.Join(FactoriesDir(userHome), name)
	st, err := os.Stat(home)
	if err != nil || !st.IsDir() {
		return "", false
	}
	return home, true
}

// FactoryFolders returns the factory folder of the default factory and each folder in the factories folder, in name order.
// A missing factories folder gives only the default folder.
func FactoryFolders(userHome string) ([]string, error) {
	out := []string{DefaultHome(userHome)}
	entries, err := os.ReadDir(FactoriesDir(userHome))
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, filepath.Join(FactoriesDir(userHome), e.Name()))
		}
	}
	return out, nil
}

// HiddenFolders returns the sessions and private folders of every factory, then the archived-factories folder and TempRoot, even when missing.
// When FactoryFolders fails, the default factory is the only factory whose folders it returns.
func HiddenFolders(userHome string) []string {
	homes, err := FactoryFolders(userHome)
	if err != nil {
		homes = []string{DefaultHome(userHome)}
	}
	out := make([]string, 0, 2*len(homes)+2)
	for _, home := range homes {
		out = append(out, filepath.Join(home, "sessions"), filepath.Join(home, PrivateFolder))
	}
	// A factory folder that someone moves here to archive it keeps its token files, and no worker or reviewer needs them.
	// The temporary folders of TempRoot hold the files of single sessions, so a session opens only its own.
	return append(out, filepath.Join(DefaultHome(userHome), "archived-factories"), TempRoot(userHome))
}

// FactoryName returns the name that a folder gets: its base name in lower case, with each character outside a-z0-9- replaced by -.
func FactoryName(folder string) string {
	name := strings.ToLower(strings.Trim(filepath.Base(filepath.Clean(folder)), "."))
	name = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}
		return '-'
	}, name)
	if len(name) > maxNameLength {
		name = name[:maxNameLength]
	}
	if strings.Trim(name, "-") == "" {
		return "factory"
	}
	return name
}

// CanonicalPath resolves symbolic links, so a folder has one spelling. It returns the cleaned path when the folder cannot be resolved.
func CanonicalPath(dir string) string {
	dir = filepath.Clean(dir)
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		return resolved
	}
	return dir
}

// WorkFolder returns the working folder that a factory folder records, or an empty string when it records none.
func WorkFolder(home string) string { return recorded(home, folderFile) }

// recorded returns the trimmed text of the file name in the factory folder home, or an empty string when it cannot read the file.
func recorded(home, name string) string {
	b, err := os.ReadFile(filepath.Join(home, name))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// registered maps each recorded working folder to the factory folders that record it, in name order.
func registered(userHome string) map[string][]string {
	out := map[string][]string{}
	entries, err := os.ReadDir(FactoriesDir(userHome))
	if err != nil {
		return out
	}
	for _, e := range entries {
		state := filepath.Join(FactoriesDir(userHome), e.Name())
		if folder := WorkFolder(state); folder != "" {
			key := CanonicalPath(folder)
			out[key] = append(out[key], state)
		}
	}
	return out
}

// FactoriesAt returns every factory folder of the nearest working folder at or above dir.
// The user's home folder is never a working folder.
func FactoriesAt(userHome, dir string) []string {
	known := registered(userHome)
	if len(known) == 0 {
		return nil
	}
	userHome = CanonicalPath(userHome)
	for d := CanonicalPath(dir); ; d = filepath.Dir(d) {
		if states, ok := known[d]; ok && d != userHome {
			return states
		}
		if d == filepath.Dir(d) {
			return nil
		}
	}
}

// NamePrefixOf returns the name prefix that the factory folder home records, or an empty string when it records none.
func NamePrefixOf(home string) string { return recorded(home, namePrefixFile) }

// FindFactory returns the first factory folder with the name prefix of the nearest working folder at or above dir that has one.
// The user's home folder is never a working folder.
func FindFactory(userHome, dir, prefix string) (string, bool) {
	known := registered(userHome)
	userHome = CanonicalPath(userHome)
	for d := CanonicalPath(dir); ; d = filepath.Dir(d) {
		if d != userHome {
			if state, ok := withPrefix(known[d], prefix); ok {
				return state, true
			}
		}
		if d == filepath.Dir(d) {
			return "", false
		}
	}
}

// PickFactory returns the factory folder that a command without a name prefix uses in dir, among the factories of FactoriesAt.
// It is the factory without a name prefix, or else the only factory. It is empty where FactoriesAt finds none,
// and several factories that all have a name prefix give a SeveralFactoriesError.
func PickFactory(userHome, dir string) (string, error) {
	homes := FactoriesAt(userHome, dir)
	if plain, ok := withPrefix(homes, ""); ok {
		return plain, nil
	}
	switch len(homes) {
	case 0:
		return "", nil
	case 1:
		return homes[0], nil
	}
	return "", &SeveralFactoriesError{Homes: homes}
}

// SeveralFactoriesError reports a folder that has several factories, all with a name prefix, so no command can choose one.
type SeveralFactoriesError struct{ Homes []string }

func (e *SeveralFactoriesError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "this folder has %d factories, and each has a name prefix. Set SFY_HOME to pick one:", len(e.Homes))
	for _, home := range e.Homes {
		fmt.Fprintf(&b, "\n  SFY_HOME=%s", home)
	}
	return b.String()
}

// ExactFactory returns the first factory folder with the name prefix whose working folder is dir itself.
// Unlike FindFactory, it ignores the factories of the folders above dir.
func ExactFactory(userHome, dir, prefix string) (string, bool) {
	return withPrefix(registered(userHome)[CanonicalPath(dir)], prefix)
}

// withPrefix returns the first of the factory folders states that records the name prefix.
func withPrefix(states []string, prefix string) (string, bool) {
	for _, state := range states {
		if NamePrefixOf(state) == prefix {
			return state, true
		}
	}
	return "", false
}

// CreateFactory makes the factory folder of a new factory for the working folder dir and records dir in it.
// The name starts with the name prefix, and the whole name is cut to maxNameLength characters.
// Two folders with one base name get the names web and web-2. A non-empty name prefix is recorded in the file name-prefix.
func CreateFactory(userHome, dir, prefix string) (string, error) {
	dir = CanonicalPath(dir)
	base := prefix + FactoryName(dir)
	if len(base) > maxNameLength {
		base = base[:maxNameLength]
	}
	if err := os.MkdirAll(FactoriesDir(userHome), 0o700); err != nil {
		return "", err
	}
	for n := 1; ; n++ {
		name := base
		if n > 1 {
			name = base + "-" + strconv.Itoa(n)
		}
		state := filepath.Join(FactoriesDir(userHome), name)
		err := os.Mkdir(state, 0o700)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		// The name prefix comes first, because the folder file makes the factory findable.
		if prefix != "" {
			if err := os.WriteFile(filepath.Join(state, namePrefixFile), []byte(prefix+"\n"), 0o600); err != nil {
				return "", err
			}
		}
		if err := os.WriteFile(filepath.Join(state, folderFile), []byte(dir+"\n"), 0o600); err != nil {
			return "", err
		}
		return state, nil
	}
}

// Describe returns the name of the factory with the factory folder home, and its working folder.
// The default factory has the name default and records no working folder, so its working folder is its factory folder.
func Describe(home string, env func(string) string) (name, folder string) {
	if folder = WorkFolder(home); folder != "" {
		return filepath.Base(filepath.Clean(home)), folder
	}
	if filepath.Clean(home) == DefaultHome(env("HOME")) {
		return defaultName, home
	}
	return filepath.Base(filepath.Clean(home)), home
}

// LabelOf returns the display label that the factory folder home records, or an empty string when it records none.
func LabelOf(home string) string { return recorded(home, LabelFile) }

// Header returns the line that names the factory, its label when it has one, and its folder.
func Header(home string, env func(string) string) string {
	name, folder := Describe(home, env)
	if label := LabelOf(home); label != "" {
		return fmt.Sprintf("Factory: %s, shown as %s (%s)", name, label, folder)
	}
	return fmt.Sprintf("Factory: %s (%s)", name, folder)
}
