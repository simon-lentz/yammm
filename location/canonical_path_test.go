package location_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/location"
)

func TestNewSourceID_RefusesANameThatLooksAbsolute(t *testing.T) {
	t.Parallel()
	const starts = "; it starts as a file-backed source's path does: with a slash, two backslashes, or a drive letter, a colon and a separator"
	for _, row := range []struct {
		name     string
		absolute bool
	}{
		{"/path/to/file", true},
		{"/etc/passwd", true},
		{"/", true},
		{"C:/path", true},
		{`C:\path`, true},
		{"C:/Windows", true},
		{"D:/file.txt", true},
		{"A:/x", true},
		{`z:\x`, true},
		{`\\server\share`, true},
		{"//server/share", true},
		{"//", true},
		{`\\`, true},

		{"1:/x", false},
		{"1:/path", false},
		{"test://unit/test.yammm", false},
		{"inline:schema", false},
		{"<stdin>", false},
		{"embedded://app/builtin.yammm", false},
		{"relative/path", false},
		{"file.txt", false},
		{"./relative", false},
		{"../parent", false},
		{"..", false},
		{`sub\dir`, false},
		{"C", false},
		{"C:", false},
		{`\single`, false},
	} {
		t.Run(strconv.Quote(row.name), func(t *testing.T) {
			t.Parallel()
			id, err := location.NewSourceID(row.name)
			if !row.absolute {
				require.NoError(t, err)
				assert.Equal(t, row.name, id.String())
				return
			}
			require.ErrorIs(t, err, location.ErrAbsolutePathSourceID)
			assert.True(t, id.IsZero())
			require.EqualError(t, err, location.ErrAbsolutePathSourceID.Error()+": "+strconv.Quote(row.name)+starts)
		})
	}
}

func TestSourceIDFromPath_IdentityText(t *testing.T) {
	t.Parallel()
	type row struct{ name, input, want string }
	var rows []row
	if runtime.GOOS == "windows" {
		rows = []row{
			{"drive path", "C:/a/b", "C:/a/b"},
			{"backslash separators", `C:\a\b`, "C:/a/b"},
			{"dotdot to the drive root", "C:/a/..", "C:/"},
			{"dotdot above the drive root keeps what follows", "C:/../x", "C:/x"},
			{"network share with backslashes", `\\server\share\file.txt`, "//server/share/file.txt"},
			{"network share with forward slashes", "//server/share/file.txt", "//server/share/file.txt"},
			{"decomposed name", "C:/Users/cafe\u0301/file.txt", "C:/Users/caf\u00e9/file.txt"},
		}
	} else {
		rows = []row{
			{"absolute path", "/a/b/c", "/a/b/c"},
			{"dotdot", "/a/../b", "/b"},
			{"double slash inside", "/a//b", "/a/b"},
			{"dot", "/a/./b", "/a/b"},
			{"dotdot and dot together", "/a/b/../c/./d", "/a/c/d"},
			{"backslash is a file-name character", `/path/with\backslash/file.txt`, `/path/with\backslash/file.txt`},
			{"trailing backslash is a file-name character", `/path/to/dir\`, `/path/to/dir\`},
			{"dotdot beside a backslash stays one name", `/a\..\b`, `/a\..\b`},
			{"leading double slash names the root", "//server/share/file.txt", "/server/share/file.txt"},
			{"leading triple slash names the root", "///server/share/file.txt", "/server/share/file.txt"},
			{"decomposed name", "/path/cafe\u0301/file.txt", "/path/caf\u00e9/file.txt"},
			{"several decomposed characters", "/path/re\u0301sume\u0301.txt", "/path/r\u00e9sum\u00e9.txt"},
			{"composed name stays composed", "/path/caf\u00e9/file.txt", "/path/caf\u00e9/file.txt"},
			// Nothing on disk answers for a spelling under a missing root, so the typed case stays.
			{"upper case under a missing root", "/nonexistent-root-7f3a/Models/schema.yammm", "/nonexistent-root-7f3a/Models/schema.yammm"},
			{"lower case under a missing root", "/nonexistent-root-7f3a/models/schema.yammm", "/nonexistent-root-7f3a/models/schema.yammm"},
		}
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			id, err := location.SourceIDFromPath(tt.input)
			require.NoError(t, err)
			assert.True(t, id.IsFilePath())
			assert.Equal(t, tt.want, id.String())
		})
	}
}

func TestSourceIDFromPath_SpellsTheWorkingDirectoryAsTheDiskDoes(t *testing.T) {
	t.Parallel()
	cwd, err := os.Getwd()
	require.NoError(t, err)
	dir := diskIdentity(t, cwd)

	for _, row := range []struct{ input, want string }{
		{".", dir},
		{cwd, dir},
		{"testfile.go", dir + "/testfile.go"},
	} {
		id, err := location.SourceIDFromPath(row.input)
		require.NoError(t, err)
		s := id.String()
		assert.Equal(t, row.want, s)
		assert.True(t, id.IsFilePath(), row.input)
		assert.False(t, id.IsZero(), row.input)
		assert.True(t, filepath.IsAbs(filepath.FromSlash(s)), "%q is not absolute", s)
		assert.NotContains(t, s, `\`)
	}
}

func TestSourceIDFromPath_SpellingsOfOnePathGiveOneIdentity(t *testing.T) {
	t.Parallel()
	root := "/"
	if runtime.GOOS == "windows" {
		root = "C:/"
	}
	tmp := t.TempDir()
	sep := string(filepath.Separator)
	subDir := filepath.Join(tmp, "sub", "dir")
	require.NoError(t, os.MkdirAll(subDir, 0o750))
	file := filepath.Join(subDir, "file.txt")
	require.NoError(t, os.WriteFile(file, []byte("test"), 0o600))

	nfcName := "caf" + string(rune(0xE9))
	for _, row := range []struct{ name, a, b, want string }{
		{"dotdot", root + "a/../b", root + "b", ""},
		{"dot", root + "a/./b", root + "a/b", ""},
		{"double slash", root + "a//b", root + "a/b", ""},
		{"dotdot and dot before a real file", subDir + sep + ".." + sep + "dir" + sep + "." + sep + "file.txt", file, diskIdentity(t, file)},
		{"decomposed and composed names", filepath.Join(tmp, "cafe\u0301"), filepath.Join(tmp, nfcName), diskIdentity(t, tmp) + "/" + nfcName},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			a, err := location.SourceIDFromPath(row.a)
			require.NoError(t, err)
			b, err := location.SourceIDFromPath(row.b)
			require.NoError(t, err)
			assert.Equal(t, b, a)
			if row.want != "" {
				assert.Equal(t, row.want, a.String())
			}
			assert.Equal(t, 42, map[location.SourceID]int{b: 42}[a])
			assert.True(t, filepath.IsAbs(filepath.FromSlash(a.String())), "%q is not absolute", a)
			assert.NotContains(t, a.String(), `\`)
			assert.NotContains(t, a.String(), "\u0301")
		})
	}
}
