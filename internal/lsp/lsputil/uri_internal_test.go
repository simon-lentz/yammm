package lsputil

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Each host's rules are judged on every host.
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
		{"linux", "http://example.com/p/a.yammm", "", true},
		{"linux", "/p/a.yammm", "", true},
		{"linux", "file:///p/a%zz.yammm", "", true},
		{"windows", "file:///1:/p/a.yammm", `\1:\p\a.yammm`, false},
	} {
		got, err := uriToPath(tt.uri, tt.goos)
		if tt.refused {
			require.Error(t, err, "%s: %s", tt.goos, tt.uri)
			continue
		}
		require.NoError(t, err, "%s: %s", tt.goos, tt.uri)
		assert.Equal(t, tt.want, got, "%s: %s", tt.goos, tt.uri)
	}
}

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
		assert.Equal(t, tt.want, pathToURI(tt.path, tt.goos), "%s: %s", tt.goos, tt.path)
		back, err := uriToPath(tt.want, tt.goos)
		require.NoError(t, err, "%s: %s", tt.goos, tt.want)
		assert.Equal(t, tt.path, back, "%s: %s", tt.goos, tt.want)
	}
}

// The refusal says what a raw backslash is, since it encodes nothing.
func TestURIToPath_NamesARawBackslashOnWindows(t *testing.T) {
	t.Parallel()
	_, err := uriToPath(`file:///C:/p/a\b.yammm`, "windows")
	assert.ErrorContains(t, err, "raw backslash")
}
