package workspace

// checkURL accepts only git's remote forms for sfy task remote: an absolute path, a URL with ://, and host:path.

import "testing"

func TestCheckURLAcceptsOnlyTheRemoteForms(t *testing.T) {
	tests := []struct {
		url    string
		accept bool
	}{
		{"/srv/git/project.git", true},
		{"https://example.com/o/r.git", true},
		{"file:///srv/git/project.git", true},
		{"git@example.com:o/r.git", true},
		{"", false},
		{"-u", false},
		{"relative/path", false},
		{"./dir:name", false},
		{"/srv/git/a\nb.git", false},
	}
	for _, tt := range tests {
		if err := checkURL(tt.url); (err == nil) != tt.accept {
			t.Errorf("checkURL(%q) = %v, want accept %v", tt.url, err, tt.accept)
		}
	}
}
