package cli

import (
	"slices"
	"strings"
	"unicode"
)

// Help returns the usage of the command that args name, and false when args do not ask for it with --help or -h.
// A flag inside a free text, after its first word, or after "--" does not ask.
func Help(args []string) (string, bool) {
	text := textStart(args)
	for i := 1; i < len(args) && args[i] != "--"; i++ {
		if args[i] == "--help" || args[i] == "-h" {
			return commandUsage(args[:i]), true
		}
		if i >= text && !isOption(args[i]) {
			break
		}
	}
	return "", false
}

// textStart returns the index of the first word of the free text of the command, or len(args) when it takes none.
func textStart(args []string) int {
	if len(args) > 0 && args[0] == "label" {
		return 1
	}
	if _, f, ok := lookup(args); ok && (f.Text || f.Verdict) {
		return f.Words + f.IDs
	}
	return len(args)
}

// isOption reports whether word looks like an option. A word with white space is a text, such as "- first point".
func isOption(word string) bool {
	return strings.HasPrefix(word, "-") && !strings.ContainsFunc(word, unicode.IsSpace)
}

// TextWords returns the words of a free text without a "--" before them.
// It reports false when the first word looks like an option and is none of options.
func TextWords(words []string, options ...string) ([]string, bool) {
	switch {
	case len(words) == 0 || slices.Contains(options, words[0]):
		return words, true
	case words[0] == "--":
		return words[1:], true
	}
	return words, !isOption(words[0])
}

// unlistedUsage holds the usage lines of the commands that the usage of sfy leaves out.
const unlistedUsage = `
  sfy factory-folder [--create | --check] [--exact]
  sfy run [-i] [--record] <env file> -- <command>...
  sfy serve`

// commandUsage returns the usage lines of the command that words name, or the whole usage when no line names it.
func commandUsage(words []string) string {
	block, _, _ := strings.Cut(usage, "\n\n")
	// Each entry is one usage line without its "  sfy" start, with the lines that continue its description.
	entries := strings.Split(block+unlistedUsage, "\n  sfy")[1:]
	for n := min(len(words), 2); n > 0; n-- {
		var found strings.Builder
		for _, entry := range entries {
			if entryNames(entry, words[:n]) {
				found.WriteString("  sfy" + entry + "\n")
			}
		}
		if found.Len() > 0 {
			return "usage:\n" + found.String()
		}
	}
	return usage
}

// entryNames reports whether the usage entry starts with the words, where "done|blocked" names both words.
func entryNames(entry string, words []string) bool {
	fields := strings.Fields(entry)
	return len(fields) >= len(words) && slices.EqualFunc(words, fields[:len(words)], func(word, field string) bool {
		return slices.Contains(strings.Split(field, "|"), word)
	})
}
