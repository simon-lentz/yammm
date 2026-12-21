package location_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/unicode/norm"

	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

func TestNewSourceID_KeepsTheName(t *testing.T) {
	t.Parallel()
	for _, name := range []string{
		"test://unit/person.yammm",
		"inline:schema",
		"<stdin>",
		"embedded://app/builtin.yammm",
		"relative/path",
		"just-a-name",
		"C:relative",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			id, err := location.NewSourceID(name)
			require.NoError(t, err)
			assert.Equal(t, name, id.String())
			assert.False(t, id.IsFilePath())
			assert.False(t, id.IsZero())
		})
	}
}

func TestNewSourceID_AdmitsPrintableCharactersAlone(t *testing.T) {
	t.Parallel()
	raceskip.Skip(t)
	var wrong []string
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if r >= 0xD800 && r <= 0xDFFF {
			continue
		}
		_, err := location.NewSourceID("test://a" + string(r) + "b")
		printable := r == ' ' || unicode.In(r, unicode.L, unicode.M, unicode.N, unicode.P, unicode.S)
		if printable && err != nil || !printable && !errors.Is(err, location.ErrUnprintableSourceID) {
			wrong = append(wrong, fmt.Sprintf("%U: %v", r, err))
		}
	}
	assert.Empty(t, wrong)
}

func TestSourceID_TheZeroValueIdentifiesNothing(t *testing.T) {
	t.Parallel()
	var id location.SourceID
	assert.True(t, id.IsZero())
	assert.False(t, id.IsFilePath())
	assert.Empty(t, id.String())
}

func TestSourceID_IsComparable(t *testing.T) {
	t.Parallel()
	for name, ids := range map[string][3]location.SourceID{
		"synthetic": {
			yammmtest.Must(location.NewSourceID("test://unit")),
			yammmtest.Must(location.NewSourceID("test://unit")),
			yammmtest.Must(location.NewSourceID("test://other")),
		},
		"file-backed": {
			yammmtest.Must(location.SourceIDFromPath(yammmtest.HostAbs("/a/b/c"))),
			yammmtest.Must(location.SourceIDFromPath(yammmtest.HostAbs("/a/b/c"))),
			yammmtest.Must(location.SourceIDFromPath(yammmtest.HostAbs("/a/b/d"))),
		},
	} {
		assert.Equal(t, ids[0], ids[1], name)
		assert.NotEqual(t, ids[0], ids[2], name)
		m := map[location.SourceID]int{ids[0]: 42}
		assert.Equal(t, 42, m[ids[1]], name)
		_, ok := m[ids[2]]
		assert.False(t, ok, name)
	}
}

func TestConstructors_AgreeOnARealFile(t *testing.T) {
	t.Parallel()

	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	sep := string(filepath.Separator)

	rows := []struct {
		name string
		rel  string
		dir  bool
		// input derives the path handed to the constructors from the created one.
		input    func(created string) string
		unixOnly bool
	}{
		{name: "plain file", rel: "plain.yammm"},
		{name: "backslash in a file name", rel: `a\b.yammm`, unixOnly: true},
		{name: "dot-dot beside a backslash", rel: `d\..\c.yammm`, unixOnly: true},
		{name: "trailing separator", rel: "dir", dir: true, input: func(p string) string { return p + sep }},
		{name: "double slash prefix", rel: "dslash.yammm", input: func(p string) string { return "/" + p }, unixOnly: true},
		{name: "decomposed name", rel: "cafe\u0301.yammm"},
	}

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			if row.unixOnly && runtime.GOOS == "windows" {
				t.Skip("the spelling names nothing distinct on Windows")
			}

			created := root + sep + row.rel
			require.True(t, filepath.Dir(created) == root && filepath.Base(created) == row.rel,
				"the host reads %q as more than one name, so the row would create a nested or cleaned path", row.rel)
			if row.dir {
				require.NoError(t, os.Mkdir(created, 0o750))
			} else {
				require.NoError(t, os.WriteFile(created, nil, 0o600))
			}
			input := created
			if row.input != nil {
				input = row.input(created)
			}

			// The two constructors share one canonicalizer, so agreement alone cannot see a dropped step.
			fromPath, err := location.SourceIDFromPath(input)
			require.NoError(t, err)
			fromResolve, _, err := location.ResolveSourcePath(input)
			require.NoError(t, err)
			assert.Equal(t, fromPath, fromResolve)
			assert.Equal(t, norm.NFC.String(fromPath.String()), fromPath.String())
		})
	}
}

func TestSourceIDFromPath_ResolvesEveryLink(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("symlink test not reliable on Windows")
	}
	tmpDir := t.TempDir()
	realDir := filepath.Join(tmpDir, "real")
	require.NoError(t, os.Mkdir(realDir, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(realDir, "file.txt"), []byte("test"), 0o600))
	linkDir := filepath.Join(tmpDir, "link")
	require.NoError(t, os.Symlink(realDir, linkDir))
	linkedFile := filepath.Join(linkDir, "file.txt")

	id, err := location.SourceIDFromPath(linkedFile)
	require.NoError(t, err)
	// The temporary directory's ancestors resolve too: /var is /private/var on macOS.
	assert.Equal(t, diskIdentity(t, linkedFile), id.String())
}

func TestSourceIDFromPath_PathsThatDoNotFullyResolve(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink/permission tests not reliable on Windows")
	}
	tmpDir := t.TempDir()

	t.Run("an untraversable directory keeps the typed tail", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root traverses a directory whatever its permission bits")
		}
		unreadableDir := filepath.Join(tmpDir, "unreadable")
		require.NoError(t, os.Mkdir(unreadableDir, 0o700))
		fileInDir := filepath.Join(unreadableDir, "file.txt")
		require.NoError(t, os.WriteFile(fileInDir, []byte("test"), 0o600))
		want := diskIdentity(t, unreadableDir) + "/file.txt"
		require.NoError(t, os.Chmod(unreadableDir, 0o000))
		defer os.Chmod(unreadableDir, 0o700) //nolint:gosec // Restore for cleanup

		id, err := location.SourceIDFromPath(fileInDir)
		require.NoError(t, err)
		assert.Equal(t, want, id.String())
	})

	t.Run("a symlink loop is refused", func(t *testing.T) {
		linkA := filepath.Join(tmpDir, "loop_a")
		linkB := filepath.Join(tmpDir, "loop_b")
		if err := os.Symlink(linkB, linkA); err != nil {
			t.Skipf("cannot create symlink: %v", err)
		}
		if err := os.Symlink(linkA, linkB); err != nil {
			t.Skipf("cannot create symlink: %v", err)
		}

		_, err := location.SourceIDFromPath(linkA)
		require.ErrorContains(t, err, linkA)
		// The message text varies by OS and locale, so the error is classified. fs.ErrNotExist would select the
		// fallback that keeps a missing tail.
		require.NotErrorIs(t, err, fs.ErrNotExist)
		require.NotErrorIs(t, err, fs.ErrPermission)
	})

	t.Run("a dangling symlink resolves to its target", func(t *testing.T) {
		brokenLink := filepath.Join(tmpDir, "broken_link")
		if err := os.Symlink("/nonexistent/target/12345", brokenLink); err != nil {
			t.Skipf("cannot create symlink: %v", err)
		}
		id, err := location.SourceIDFromPath(brokenLink)
		require.NoError(t, err)
		want, err := location.SourceIDFromPath("/nonexistent/target/12345")
		require.NoError(t, err)
		assert.Equal(t, want, id)
		assert.False(t, id.IsZero())
	})
}

func TestSourceID_Rel(t *testing.T) {
	t.Parallel()

	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	id := func(parts ...string) location.SourceID {
		return yammmtest.Must(location.SourceIDFromPath(filepath.Join(append([]string{base}, parts...)...)))
	}
	fsRoot := yammmtest.Must(location.SourceIDFromPath(filepath.VolumeName(base) + string(filepath.Separator)))

	for _, tc := range []struct {
		name string
		src  location.SourceID
		base location.SourceID
		want string
		ok   bool
	}{
		{"under", id("x", "a.yammm"), id(), "x/a.yammm", true},
		{"two directories down", id("x", "y", "a.yammm"), id(), "x/y/a.yammm", true},
		{"under a decomposed name", id("cafe\u0301", "a.yammm"), id("cafe\u0301"), "a.yammm", true},
		{"a decomposed sibling", id("cafe\u0301", "a.yammm"), id("lib"), "../caf\u00e9/a.yammm", true},
		{"a sibling directory that shares the base's prefix", id("pq", "a.yammm"), id("p"), "../pq/a.yammm", true},
		{"above", id("a.yammm"), id("s", "t"), "../../a.yammm", true},
		{"the filesystem root holds every absolute path", id("a.yammm"), fsRoot, strings.TrimPrefix(id("a.yammm").String(), fsRoot.String()), true},
		{"the base itself", id(), id(), "", false},
		{"an ancestor of the base", id(), id("x"), "", false},
		{"the filesystem root itself", fsRoot, fsRoot, "", false},
		{"a synthetic source", yammmtest.Must(location.NewSourceID("embedded://app/a.yammm")), id(), "", false},
		{"a zero source", location.SourceID{}, id(), "", false},
		{"a synthetic base", id("a.yammm"), yammmtest.Must(location.NewSourceID("embedded://app")), "", false},
		{"a zero base", id("a.yammm"), location.SourceID{}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := tc.src.Rel(tc.base)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.ok, ok)
		})
	}
}

// Rel runs once per located issue. A source under the base is a slice of its own text, and one beside it
// allocates its one result.
func TestSourceID_Rel_AllocatesOnlyToClimb(t *testing.T) {
	base := yammmtest.Must(location.SourceIDFromPath(yammmtest.HostAbs("/r")))
	for _, c := range []struct {
		name string
		path string
		want float64
	}{
		{"under the base", "/r/a/b/c.yammm", 0},
		{"beside the base", "/s/a/b/c.yammm", 1},
	} {
		id := yammmtest.Must(location.SourceIDFromPath(yammmtest.HostAbs(c.path)))
		assert.Equal(t, c.want, testing.AllocsPerRun(100, func() { _, _ = id.Rel(base) }), c.name)
	}
}
