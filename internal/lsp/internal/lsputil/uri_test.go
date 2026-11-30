package lsputil

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/yammmtest"
)

func TestIsMarkdownURI(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		uri  string
		want bool
	}{
		{"md extension", "file:///path/to/file.md", true},
		{"markdown extension", "file:///path/to/file.markdown", true},
		{"uppercase MD", "file:///path/to/file.MD", true},
		{"yammm file", "file:///path/to/file.yammm", false},
		{"txt file", "file:///path/to/file.txt", false},
		{"invalid URI", "not-a-uri", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, IsMarkdownURI(tt.uri))
		})
	}
}

func TestIsYammmURI(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		uri  string
		want bool
	}{
		{"yammm extension", "file:///path/to/file.yammm", true},
		{"uppercase YAMMM", "file:///path/to/file.YAMMM", true},
		{"md file", "file:///path/to/file.md", false},
		{"invalid URI", "not-a-uri", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, IsYammmURI(tt.uri))
		})
	}
}

func TestURIToPath(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		uri     string
		want    string
		wantErr bool
	}{
		{"simple", "file:///foo/bar.yammm", "/foo/bar.yammm", false},
		{"percent encoded space", "file:///foo/bar%20baz.yammm", "/foo/bar baz.yammm", false},
		{"nested path", "file:///a/b/c/d.yammm", "/a/b/c/d.yammm", false},
		{"non-file scheme", "http://example.com/foo", "", true},
		{"no scheme", "/foo/bar.yammm", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.wantErr {
				_, err := URIToPath(tt.uri)
				assert.Error(t, err)
				return
			}
			got, err := URIToPath(yammmtest.FileURI(strings.TrimPrefix(tt.uri, "file://")))
			require.NoError(t, err)
			assert.Equal(t, yammmtest.HostAbs(tt.want), got)
		})
	}
}

func TestPathToURI(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		path string
		want string
	}{
		{"simple", "/foo/bar.yammm", "file:///foo/bar.yammm"},
		{"with space", "/foo/bar baz.yammm", "file:///foo/bar%20baz.yammm"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := PathToURI(yammmtest.HostAbs(tt.path))
			assert.Equal(t, yammmtest.FileURI(strings.TrimPrefix(tt.want, "file://")), got)
		})
	}
}

// RFC 8089 read on each host's rules, so every host's test judges both.
func TestURIToPath_ReadsAFileURIByRFC8089(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		goos, uri, want string
		refused         bool
	}{
		{"linux", "file:///p/a.yammm", "/p/a.yammm", false},
		{"linux", "file://localhost/p/a.yammm", "/p/a.yammm", false},
		{"linux", "file://LOCALHOST/p/a.yammm", "/p/a.yammm", false},
		{"linux", "file://server/share/a.yammm", "", true},
		{"linux", "file://", "", true},
		{"windows", "file:///C:/p/a.yammm", `C:\p\a.yammm`, false},
		{"windows", "file:///c:/p/a.yammm", `c:\p\a.yammm`, false},
		{"windows", "file:///c%3A/p/a.yammm", `c:\p\a.yammm`, false},
		{"windows", "file:///C%3a/p/a.yammm", `C:\p\a.yammm`, false},
		{"windows", "file://localhost/C:/p/a.yammm", `C:\p\a.yammm`, false},
		{"windows", "file://localhost/c%3A/p/a.yammm", `c:\p\a.yammm`, false},
		{"windows", "file://localhost/C$/p/a.yammm", `\\localhost\C$\p\a.yammm`, false},
		{"windows", "file://LOCALHOST/share/a.yammm", `\\LOCALHOST\share\a.yammm`, false},
		{"windows", "file://server/share/p/a.yammm", `\\server\share\p\a.yammm`, false},
		{"windows", "file:///p/a.yammm", `\p\a.yammm`, false},
		{"windows", "file:///C:", `C:\`, false},
		{"windows", "file:///C:/", `C:\`, false},
		{"windows", "file://%3F/Volume%7Bab%7D/p/a.yammm", `\\?\Volume{ab}\p\a.yammm`, false},
		{"windows", "file://%3f/C:/p/a.yammm", `\\?\C:\p\a.yammm`, false},
		{"windows", "file://server:445/share/a.yammm", "", true},
		{"windows", "file:///C:/p/a%5Cb.yammm", "", true},
		{"windows", "file:///C:/p/a%2fb.yammm", "", true},
		{"linux", "file:///p/a%2Fb.yammm", "", true},
		{"linux", "file:///p/a%00b.yammm", "", true},
		{"darwin", "file:///p/a%00b.yammm", "", true},
		{"windows", "file:///C:/p/a%00b.yammm", "", true},
		{"windows", "file://%3F/C:/p/a%00b.yammm", "", true},
		{"windows", "file://server/share/a%00b.yammm", "", true},
		{"linux", "file:///p/a%5Cb.yammm", `/p/a\b.yammm`, false},
		{"darwin", "file:///p/a%5Cb.yammm", `/p/a\b.yammm`, false},
		{"darwin", "file://localhost:8080/p/a.yammm", "", true},
		{"linux", "file:///p/café/a%2Fb.yammm", "", true},
		{"linux", "file:///p/a b/c%2fd.yammm", "", true},
		{"windows", "file:///C:/café/a%5Cb.yammm", "", true},
		{"windows", "file:///C:/a b/c%2Fd.yammm", "", true},
		{"linux", "file:///p/café/a b.yammm", "/p/café/a b.yammm", false},
		{"windows", "file:///C:/a\\b.yammm", "", true},
		{"linux", "file:///p/a\\b.yammm", `/p/a\b.yammm`, false},
		{"darwin", "file:///p/a\\b.yammm", `/p/a\b.yammm`, false},
		{"windows", "file://localhost:/C:/p/a.yammm", "", true},
		{"windows", "file://server:/share/a.yammm", "", true},
		{"windows", "file://[::1]/share/a.yammm", "", true},
		{"windows", "file://user@server/share/a.yammm", "", true},
		{"windows", "file://user:pw@localhost/C:/p/a.yammm", "", true},
		{"linux", "file://user@localhost/p/a.yammm", "", true},
		{"darwin", "file://localhost:/p/a.yammm", "", true},
		{"windows", "file://%3F/C:/p/a%2Fb.yammm", "", true},
		{"windows", "file://%3F/C:/café/a%2Fb.yammm", "", true},
		{"windows", "file://%3F/C:/p/a%5Cb.yammm", "", true},
		{"windows", "file://%3F/C:/p/a\\b.yammm", "", true},
		{"windows", "file://127.0.0.1/share/a.yammm", `\\127.0.0.1\share\a.yammm`, false},
	} {
		got, err := uriToPath(tt.uri, tt.goos)
		if tt.refused {
			if err == nil {
				t.Errorf("%s: uriToPath(%q) = %q, want a refusal", tt.goos, tt.uri, got)
			}
			continue
		}
		if err != nil || got != tt.want {
			t.Errorf("%s: uriToPath(%q) = %q, %v; want %q", tt.goos, tt.uri, got, err, tt.want)
		}
	}
}

// A UNC path is written with its server as the authority, never file:////server/....
func TestPathToURI_WritesAFileURIByRFC8089(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ goos, path, want string }{
		{"linux", "/p/a b.yammm", "file:///p/a%20b.yammm"},
		{"windows", `C:\p\a.yammm`, "file:///C:/p/a.yammm"},
		{"windows", `\\server\share\p\a.yammm`, "file://server/share/p/a.yammm"},
		{"windows", `\\localhost\C$\p\a.yammm`, "file://localhost/C$/p/a.yammm"},
		{"windows", `\p\a.yammm`, "file:///p/a.yammm"},
		{"windows", `\\?\Volume{ab}\p\a.yammm`, "file://%3F/Volume%7Bab%7D/p/a.yammm"},
		{"linux", `/p/a\b.yammm`, "file:///p/a%5Cb.yammm"},
		{"darwin", `/p/a\b.yammm`, "file:///p/a%5Cb.yammm"},
	} {
		if got := pathToURI(tt.path, tt.goos); got != tt.want {
			t.Errorf("%s: pathToURI(%q) = %q, want %q", tt.goos, tt.path, got, tt.want)
		}
		if back, err := uriToPath(tt.want, tt.goos); err != nil || back != tt.path {
			t.Errorf("%s: uriToPath(%q) = %q, %v; want %q back", tt.goos, tt.want, back, err, tt.path)
		}
	}
}

// On Windows a raw backslash is refused as what it is: no URI holds one, and it
// encodes nothing.
func TestURIToPath_NamesARawBackslashOnWindows(t *testing.T) {
	t.Parallel()
	_, err := uriToPath(`file:///C:/p/a\b.yammm`, "windows")
	if err == nil || !strings.Contains(err.Error(), "raw backslash") {
		t.Errorf("uriToPath of a raw backslash = %v, want a refusal that names a raw backslash", err)
	}
}
