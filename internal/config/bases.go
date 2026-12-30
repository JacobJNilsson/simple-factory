package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// BasesFile is the file in a factory folder that lists its bases, one folder per line.
// A base is a folder with the shape of a factory definition that sits below the factory folder.
const BasesFile = "bases"

// The mode bits that syscall.Access takes, which the syscall package does not name.
const (
	accessSearch = 1
	accessRead   = 4
)

// BaseError is a line of a bases file that sfy refuses.
type BaseError struct {
	File string
	// Line counts every line of the file from 1.
	Line int
	// Dir is the folder that the line names. A path that is not absolute stays as the line has it.
	Dir    string
	Reason string
}

func (e *BaseError) Error() string {
	return fmt.Sprintf("config: %s:%d: base %s: %s", e.File, e.Line, e.Dir, e.Reason)
}

// Bases returns the base folders that the bases file of the factory folder home lists, lowest first.
// It skips empty lines and lines that start with #, and a factory folder without the file has no bases.
// A line that sfy refuses gives a *BaseError. A folder that is already an override of the walk from userHome is such a line.
func Bases(home, userHome string) ([]string, error) {
	return bases(home, userHome, os.Geteuid())
}

// bases is Bases for a user id, so a test can name an owner that it cannot create.
func bases(home, userHome string, uid int) ([]string, error) {
	file := filepath.Join(home, BasesFile)
	text, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	taken := takenFolders(home, WorkFolder(home), userHome)
	var out []string
	for i, line := range strings.Split(string(text), "\n") {
		dir := strings.TrimSpace(line)
		if dir == "" || strings.HasPrefix(dir, "#") {
			continue
		}
		dir, reason := baseRefusal(dir, uid, taken)
		if reason != "" {
			return nil, &BaseError{File: file, Line: i + 1, Dir: dir, Reason: reason}
		}
		taken[CanonicalPath(dir)] = "is listed twice"
		out = append(out, dir)
	}
	return out, nil
}

// takenFolders maps the canonical path of each folder that no line of a bases file may name to the reason.
func takenFolders(home, work, userHome string) map[string]string {
	taken := map[string]string{}
	for _, folder := range walkFolders(work, userHome) {
		taken[CanonicalPath(filepath.Join(folder, OverrideDir))] = "is also an override of this factory"
	}
	taken[CanonicalPath(filepath.Join(home, LocalLayer))] = "is the local layer"
	// The factory folder comes after the walk, because the default factory's folder is on the walk too.
	taken[CanonicalPath(home)] = "is the factory folder"
	return taken
}

// baseRefusal returns why sfy refuses dir as a base, or an empty string, and the cleaned form of an absolute dir.
func baseRefusal(dir string, uid int, taken map[string]string) (cleaned, reason string) {
	if !filepath.IsAbs(dir) {
		return dir, "not an absolute path"
	}
	dir = filepath.Clean(dir)
	if reason := folderRefusal(dir, uid); reason != "" {
		return dir, reason
	}
	return dir, taken[CanonicalPath(dir)]
}

// IgnoredBases returns the path of each bases file in another layer of the factory folder home, in layer order.
// Only the bases file of the factory folder counts, so sfy adds no layer from these files.
// It never lists ~/.sfy, whose bases file belongs to the default factory, or an override that sfy skips.
func IgnoredBases(home, userHome string) ([]string, error) {
	layers, err := Layers(home, userHome)
	if err != nil {
		return nil, err
	}
	exempt := map[string]bool{CanonicalPath(home): true, CanonicalPath(DefaultHome(userHome)): true}
	var out []string
	for _, dir := range layers {
		if exempt[CanonicalPath(dir)] {
			continue
		}
		file := filepath.Join(dir, BasesFile)
		_, err := os.Stat(file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("config: %w", err)
		}
		out = append(out, file)
	}
	return out, nil
}

// folderRefusal returns why sfy refuses the folder dir as a base, or an empty string when the folder itself is fit.
func folderRefusal(dir string, uid int) string {
	st, err := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "does not exist"
	}
	if err != nil {
		// The cause leaves out the path, which the BaseError already names.
		return errors.Unwrap(err).Error()
	}
	if !st.IsDir() {
		return "is not a folder"
	}
	if reason := skipReason(st, uid); reason != "" {
		return reason
	}
	// Stat succeeds on a folder with mode 0000, so a later read of a file inside would fail without the line.
	if syscall.Access(dir, accessRead|accessSearch) != nil {
		return "the user cannot read and search it"
	}
	return ""
}
