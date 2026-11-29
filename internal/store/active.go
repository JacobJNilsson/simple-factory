package store

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

// Active returns the ids of the active tasks in the store at dir, in number order, from their state.json files alone.
// A task without state.json adds none, and a state.json that it cannot read or parse adds its id, so a damaged file never lowers the count.
func Active(dir string) ([]string, error) {
	tasks := filepath.Join(dir, "tasks")
	entries, err := os.ReadDir(tasks)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() || !taskID.MatchString(e.Name()) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(tasks, e.Name(), "state.json"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		var st stateFile
		if err != nil || json.Unmarshal(raw, &st) != nil || st.State.Active() {
			out = append(out, e.Name())
		}
	}
	sort.Slice(out, func(i, j int) bool { return number(out[i]) < number(out[j]) })
	return out, nil
}
