package yammmtest

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestHostAbs_IsAbsoluteAndKeepsThePath(t *testing.T) {
	t.Parallel()
	for _, p := range []string{"/project", "/foo/bar baz.yammm", "/a/b/c/d.yammm"} {
		got := HostAbs(p)
		assert.True(t, filepath.IsAbs(got), "HostAbs(%q) = %q, which this host does not read as absolute", p, got)
		assert.Equal(t, p, filepath.ToSlash(strings.TrimPrefix(got, filepath.VolumeName(got))), got)
	}
}

// Callers compare the URI as a string with lsputil.PathToURI's output, which spells the empty authority
// "file:///".
func TestFileURI_NamesHostAbs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		uriPath     string
		want        string
		wantWindows string
	}{
		{"/foo/bar.yammm", "file:///foo/bar.yammm", "file:///C:/foo/bar.yammm"},
		{"/foo/bar%20baz.yammm", "file:///foo/bar%20baz.yammm", "file:///C:/foo/bar%20baz.yammm"},
	}
	for _, tt := range tests {
		want := tt.want
		if runtime.GOOS == "windows" {
			want = tt.wantWindows
		}
		assert.Equal(t, want, FileURI(tt.uriPath), tt.uriPath)
	}
}

func TestHostAbsAndFileURI_PanicOnARelativePath(t *testing.T) {
	t.Parallel()
	helpers := map[string]func(string) string{"HostAbs": HostAbs, "FileURI": FileURI}
	for name, helper := range helpers {
		for _, p := range []string{"", "project/x.yammm", `C:\project\x.yammm`} {
			assert.True(t, panics(func() { helper(p) }), "%s(%q) returned without a panic", name, p)
		}
	}
}

func panics(f func()) (panicked bool) {
	defer func() { panicked = recover() != nil }()
	f()
	return false
}
