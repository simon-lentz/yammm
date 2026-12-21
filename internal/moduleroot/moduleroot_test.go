package moduleroot_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

const notBlankOrComment = "is neither blank nor a comment; a marker holds only blank lines and # comment lines"

func TestFind_ReturnsTheNearestMarkerDirectory(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	rows := []struct {
		name    string
		markers []string
		start   string
		want    string
	}{
		{"a marker in the start directory", []string{"a"}, "a", "a"},
		{"the nearer of two ancestors", []string{"outer", "outer/mid"}, "outer/mid/inner", "outer/mid"},
		{"no marker on the chain", nil, "a/b/c", ""},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			tmp := t.TempDir()
			start := mkdirs(t, tmp, row.start)
			for _, dir := range row.markers {
				writeMarker(t, filepath.Join(tmp, dir), "# a marker\n")
			}

			root, found, err := moduleroot.Find(start)
			require.NoError(t, err)
			if row.want == "" {
				assert.False(t, found)
				assert.Empty(t, root, "a miss returns no root, so a caller can insert its own tier")
				return
			}
			assert.True(t, found)
			assert.Equal(t, canonicalPath(t, filepath.Join(tmp, row.want)), root)
		})
	}
}

func TestFind_AcceptsAWellFormedMarker(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	for name, plant := range map[string]func(t *testing.T, dir string){
		"empty":                     content(""),
		"comments":                  content("# one\n#two\n"),
		"blank lines":               content("\n\n\n"),
		"indented comment":          content("   # indented\n"),
		"trailing whitespace":       content("# c   \n   \n"),
		"crlf":                      content("# one\r\n\r\n"),
		"bare cr":                   content("# one\r\r# two\r"),
		"a comment after a bare cr": content("# one\r#two\n"),
		"tab-indented comment":      content("\t # tab\n"),
		"no trailing newline":       content("# one"),
		"exactly 64 KiB":            content(strings.Repeat("\n", 64<<10)),
		"a symlink to a marker file": func(t *testing.T, dir string) {
			t.Helper()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "target"), []byte("# one\n"), 0o600))
			symlinkTo("target")(t, dir)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			plant(t, dir)

			root, found, err := moduleroot.Find(dir)
			require.NoError(t, err)
			assert.True(t, found)
			assert.Equal(t, canonicalPath(t, dir), root)
		})
	}
}

func TestFind_RefusesAMalformedMarker(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	rows := map[string]struct {
		plant  func(t *testing.T, dir string)
		line   int
		reason string
	}{
		"non-comment line":        {content("module foo\n"), 1, notBlankOrComment},
		"non-comment after blank": {content("\n\nmodule foo\n"), 3, notBlankOrComment},
		"comment then content":    {content("# ok\nnot ok\n"), 2, notBlankOrComment},
		"content after a bare cr": {content("# ok\rmodule foo\n"), 2, notBlankOrComment},
		"content after cr lf":     {content("# ok\r\nmodule foo"), 2, notBlankOrComment},
		"content after cr cr":     {content("# ok\r\rmodule foo"), 3, notBlankOrComment},
		"content after lf cr":     {content("# ok\n\rmodule foo"), 3, notBlankOrComment},
		// Spaces and tabs alone lead a comment or make a line blank.
		"no-break space before #": {content("\u00a0# ok\n"), 1, notBlankOrComment},
		"no-break space alone":    {content("# ok\n\u00a0\n"), 2, notBlankOrComment},
		"ideographic space alone": {content("\u3000\n"), 1, notBlankOrComment},
		"next line before #":      {content("\u0085# ok\n"), 1, notBlankOrComment},
		"vertical tab before #":   {content("\v# ok\n"), 1, notBlankOrComment},
		"form feed alone":         {content("\f\n"), 1, notBlankOrComment},
		"utf-8 BOM":               {content("\ufeff# ok\n"), 1, "starts with a UTF-8 byte order mark"},
		"one byte over 64 KiB": {
			content(strings.Repeat("\n", 64<<10+1)), 0,
			"larger than 65536 bytes; a marker holds blank lines and comment lines only",
		},
		"a directory":              {markerDirectory, 0, "is a directory, not a marker file"},
		"a symlink to a directory": {symlinkTo("."), 0, "is a directory, not a marker file"},
		"a dangling symlink":       {symlinkTo("does-not-exist"), 0, "symlink does not resolve to a readable file"},
		"a symlink to a device":    {symlinkTo(os.DevNull), 0, "is not a regular file"},
	}
	for name, row := range rows {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			row.plant(t, dir)

			root, found, err := moduleroot.Find(dir)
			malformed, ok := errors.AsType[*moduleroot.MalformedError](err)
			require.True(t, ok, "error %v is not a *MalformedError", err)
			yammmtest.Diff(t, &moduleroot.MalformedError{
				Path:   filepath.Join(canonicalPath(t, dir), moduleroot.Marker),
				Line:   row.line,
				Reason: row.reason,
			}, malformed)
			assert.False(t, found)
			assert.Empty(t, root)
		})
	}
}

func TestFind_FailsOnAMarkerItCannotRead(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a mode of 0 denies a read only to an unprivileged Unix process")
	}
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	dir := t.TempDir()
	writeMarker(t, dir, "")
	require.NoError(t, os.Chmod(filepath.Join(dir, moduleroot.Marker), 0))

	root, found, err := moduleroot.Find(dir)
	require.ErrorIs(t, err, fs.ErrPermission)
	_, malformed := errors.AsType[*moduleroot.MalformedError](err)
	assert.False(t, malformed, "an unreadable marker is an I/O failure, not a malformed marker")
	assert.False(t, found)
	assert.Empty(t, root)
}

func TestFind_WalksTheCanonicalChain(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs elevation on Windows")
	}
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	tmp := t.TempDir()
	real := mkdirs(t, tmp, "real", "pkg")
	writeMarker(t, filepath.Dir(real), "")
	link := filepath.Join(tmp, "link")
	require.NoError(t, os.Symlink(filepath.Dir(real), link))

	direct, found, err := moduleroot.Find(real)
	require.NoError(t, err)
	require.True(t, found)
	viaLink, found, err := moduleroot.Find(filepath.Join(link, "pkg"))
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, direct, viaLink, "the walk from a symlinked path runs on the resolved chain")
}

func TestFind_SpellsTheRootAsItsDirectoryListsIt(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	base := t.TempDir()
	if !yammmtest.CaseFoldingFilesystem(t, base) {
		t.Skip("the filesystem is case-sensitive, so two spellings name two directories")
	}
	root := mkdirs(t, base, "Proj")
	mkdirs(t, root, "Sub")
	writeMarker(t, root, "")

	typed := filepath.Join(base, "proj", "sub")
	got, found, err := moduleroot.Find(typed)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, canonicalPath(t, filepath.Dir(typed)), got)
}

// An empty path must not start the walk from the working directory.
func TestFind_RefusesAPathTheResolverRefuses(t *testing.T) {
	t.Parallel()

	rows := []struct {
		name string
		dir  string
		want error
	}{
		{"an empty path", "", location.ErrEmptyPath},
		{"a path that is not valid UTF-8", "caf\xff", location.ErrInvalidUTF8Path},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			root, found, err := moduleroot.Find(row.dir)
			require.ErrorIs(t, err, row.want)
			assert.False(t, found)
			assert.Empty(t, root)
		})
	}
}

func TestResolve(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	rows := []struct {
		name         string
		configured   string
		parentMarker func(t *testing.T, dir string)
		wantRoot     func(t *testing.T, entryDir string) string
		wantOrigin   string
	}{
		{
			name:         "a configured root wins without a walk",
			configured:   "configured",
			parentMarker: content("module foo\n"),
			wantRoot:     func(*testing.T, string) string { return "configured" },
			wantOrigin:   diagnostic.ModuleRootExplicit,
		},
		{
			name:         "a marker above the entry",
			parentMarker: content(""),
			wantRoot: func(t *testing.T, entryDir string) string {
				t.Helper()
				return canonicalPath(t, filepath.Dir(entryDir))
			},
			wantOrigin: diagnostic.ModuleRootDiscovered,
		},
		{
			name:       "no marker: the entry's directory",
			wantRoot:   func(_ *testing.T, entryDir string) string { return entryDir },
			wantOrigin: diagnostic.ModuleRootDefault,
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			entryDir := mkdirs(t, t.TempDir(), "schemas")
			if row.parentMarker != nil {
				row.parentMarker(t, filepath.Dir(entryDir))
			}

			root, origin, err := moduleroot.Resolve(row.configured, filepath.Join(entryDir, "main.yammm"))
			require.NoError(t, err)
			assert.Equal(t, row.wantRoot(t, entryDir), root)
			assert.Equal(t, row.wantOrigin, origin)
		})
	}

	t.Run("a malformed marker", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeMarker(t, dir, "module foo\n")

		root, origin, err := moduleroot.Resolve("", filepath.Join(dir, "main.yammm"))
		_, ok := errors.AsType[*moduleroot.MalformedError](err)
		require.True(t, ok, "error %v is not a *MalformedError", err)
		assert.Empty(t, root)
		assert.Empty(t, origin)
	})
}

func TestIssue(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	lineDir, fileDir := t.TempDir(), t.TempDir()
	writeMarker(t, lineDir, "# ok\nnot ok\n")
	markerDirectory(t, fileDir)
	// A decomposed name makes the module_root identity, which is NFC, differ from the host path.
	nfdDir := mkdirs(t, t.TempDir(), "cafe\u0301")
	writeMarker(t, nfdDir, "# ok\nnot ok\n")
	findErr := func(dir string) error {
		_, _, err := moduleroot.Find(dir)
		require.Error(t, err)
		return err
	}
	marker := func(dir string) string { return filepath.Join(canonicalPath(t, dir), moduleroot.Marker) }
	rootDetails := func(dir string) []diagnostic.Detail {
		id, err := location.SourceIDFromPath(dir)
		require.NoError(t, err)
		return []diagnostic.Detail{
			{Key: diagnostic.DetailKeyModuleRoot, Value: id.String()},
			{Key: diagnostic.DetailKeyModuleRootOrigin, Value: diagnostic.ModuleRootDiscovered},
		}
	}

	rows := []struct {
		name     string
		err      error
		severity diagnostic.Severity
		code     diagnostic.Code
		message  string
		details  []diagnostic.Detail
	}{
		{
			// A marker is user content, so it is reported as an invalid schema is.
			name: "a line that breaks the marker rule", err: findErr(lineDir),
			severity: diagnostic.Error, code: moduleroot.MalformedMarker,
			message: "malformed module root marker " + marker(lineDir) + ": line 2: " + notBlankOrComment,
			details: rootDetails(lineDir),
		},
		{
			name: "a marker that breaks the rule as a whole", err: findErr(fileDir),
			severity: diagnostic.Error, code: moduleroot.MalformedMarker,
			message: "malformed module root marker " + marker(fileDir) + ": is a directory, not a marker file",
			details: rootDetails(fileDir),
		},
		{
			name: "a root whose host spelling is not its identity", err: findErr(nfdDir),
			severity: diagnostic.Error, code: moduleroot.MalformedMarker,
			message: "malformed module root marker " + marker(nfdDir) + ": line 2: " + notBlankOrComment,
			details: rootDetails(nfdDir),
		},
		{
			name: "any other error", err: errors.New("permission denied"),
			severity: diagnostic.Fatal, code: moduleroot.LoadIOFailure,
			message: "permission denied",
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			issue := moduleroot.Issue(row.err)
			assert.Equal(t, row.severity, issue.Severity())
			assert.Equal(t, row.code, issue.Code())
			assert.Equal(t, row.message, issue.Message())
			yammmtest.Diff(t, row.details, issue.Details())
		})
	}
}

func writeMarker(t *testing.T, dir, text string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, moduleroot.Marker), []byte(text), 0o600))
}

func content(text string) func(t *testing.T, dir string) {
	return func(t *testing.T, dir string) {
		t.Helper()
		writeMarker(t, dir, text)
	}
}

func markerDirectory(t *testing.T, dir string) {
	t.Helper()
	require.NoError(t, os.Mkdir(filepath.Join(dir, moduleroot.Marker), 0o750))
}

func symlinkTo(target string) func(t *testing.T, dir string) {
	return func(t *testing.T, dir string) {
		t.Helper()
		if runtime.GOOS == "windows" {
			t.Skip("symlink creation needs elevation on Windows")
		}
		require.NoError(t, os.Symlink(target, filepath.Join(dir, moduleroot.Marker)))
	}
}

func mkdirs(t *testing.T, root string, parts ...string) string {
	t.Helper()
	dir := filepath.Join(append([]string{root}, parts...)...)
	require.NoError(t, os.MkdirAll(dir, 0o750))
	return dir
}

// canonicalPath is the existing path as its directories list it, read by [yammmtest.DiskSpelling], which
// shares no code with the resolver.
func canonicalPath(t *testing.T, path string) string {
	t.Helper()
	spelled, err := yammmtest.DiskSpelling(path)
	require.NoError(t, err)
	return spelled
}
