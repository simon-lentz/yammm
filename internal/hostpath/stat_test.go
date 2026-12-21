package hostpath_test

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/hostpath"
)

// The climb's hand-built path through the link's target passes PATH_MAX and fails on its length, where the
// kernel answers missing.
func TestStat_UnderADanglingLinkWithALongTargetIsMissing(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs elevation on Windows")
	}
	dir := t.TempDir()
	parts := slices.Repeat([]string{strings.Repeat("m", 200)}, 5)
	parts = append(parts, strings.Repeat("m", 1014-len(filepath.Join(parts...))-1))
	link := filepath.Join(dir, "l")
	require.NoError(t, os.Symlink(filepath.Join(parts...), link))
	_, err := hostpath.Stat(filepath.Join(link, "x"))
	require.ErrorIs(t, err, fs.ErrNotExist)
	assert.NotErrorIs(t, err, hostpath.ErrNotDirectory)
}

func TestOpenFile_NamesThePathOnce(t *testing.T) {
	t.Parallel()
	p := filepath.Join(t.TempDir(), "missing.yammm")
	_, err := hostpath.OpenFile(p, os.O_RDONLY)
	require.ErrorIs(t, err, fs.ErrNotExist)
	assert.Equal(t, 1, strings.Count(err.Error(), p), err.Error())
}

func TestHop_ReadsTheTargetFromTheLinksDirectoryUncleaned(t *testing.T) {
	sep := string(filepath.Separator)
	d := filepath.Join(t.TempDir(), "d")
	require.NoError(t, os.MkdirAll(filepath.Join(d, "m"), 0o750))
	abs := filepath.Join(t.TempDir(), "x")
	symlink(t, "t", filepath.Join(d, "l"))
	symlink(t, ".."+sep+"t", filepath.Join(d, "up"))
	symlink(t, abs, filepath.Join(d, "abs"))
	type row struct{ link, want string }
	rows := []row{
		{d + sep + "l", d + sep + "t"},
		{d + sep + "up", d + sep + ".." + sep + "t"},
		{d + sep + "m" + sep + ".." + sep + "l", d + sep + "m" + sep + ".." + sep + "t"},
		{d + sep + "abs", abs},
	}
	if runtime.GOOS == "windows" {
		// A target rooted with no volume is on the link's own volume.
		symlink(t, sep+"t", filepath.Join(d, "rooted"))
		rows = append(rows, row{d + sep + "rooted", filepath.VolumeName(d) + sep + "t"})
	}
	// A link in the root adds no second separator.
	entries, err := os.ReadDir(sep)
	require.NoError(t, err)
	for _, e := range entries {
		if e.Type()&fs.ModeSymlink == 0 {
			continue
		}
		if dest, err := os.Readlink(sep + e.Name()); err == nil && dest != "" && !filepath.IsAbs(dest) && !os.IsPathSeparator(dest[0]) {
			rows = append(rows, row{sep + e.Name(), sep + dest})
			break
		}
	}
	for _, r := range rows {
		got, err := hostpath.Hop(r.link)
		require.NoError(t, err, r.link)
		assert.Equal(t, r.want, got, r.link)
	}
	t.Chdir(d)
	got, err := hostpath.Hop("l")
	require.NoError(t, err)
	assert.Equal(t, "."+sep+"t", got)
}

func TestHop_NamesTheFileTheKernelReaches(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "real", "deep", "x"), 0o750))
	symlink(t, filepath.Join("real", "deep", "x"), filepath.Join(root, "lr"))
	sep := string(filepath.Separator)
	for name, dest := range map[string]string{
		"u.json": "lr" + sep + ".." + sep + "e.json",
		"a.json": root + sep + "lr" + sep + ".." + sep + "f.json",
	} {
		link := filepath.Join(root, name)
		require.NoError(t, os.Symlink(dest, link))
		require.NoError(t, os.WriteFile(link, []byte("k"), 0o600))
		want, err := os.Stat(link)
		require.NoError(t, err)
		hop, err := hostpath.Hop(link)
		require.NoError(t, err)
		got, err := os.Lstat(hop)
		require.NoError(t, err, "Hop(%q) = %q", link, hop)
		assert.True(t, os.SameFile(want, got), "Hop(%q) = %q names another file", link, hop)
	}
}

// darwin's kernel answers an empty target with ENOENT.
func TestHop_AnEmptyTargetReachesNothing(t *testing.T) {
	t.Parallel()
	link := filepath.Join(t.TempDir(), "empty")
	if err := os.Symlink("", link); err != nil {
		t.Skipf("this host makes no link with an empty target: %v", err)
	}
	_, err := hostpath.Hop(link)
	require.ErrorIs(t, err, fs.ErrNotExist)
}

func TestOpenRegular_RefusesAnythingButARegularFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	require.NoError(t, os.WriteFile(file, []byte("held"), 0o600))
	refused := errors.New("refused")
	openPath := func(p string) func(int) (*os.File, error) {
		return func(flag int) (*os.File, error) { return os.OpenFile(p, flag, 0) }
	}
	refuse := func(int) (*os.File, error) { return nil, refused }
	stat := func(p string) func() (fs.FileInfo, error) { return func() (fs.FileInfo, error) { return os.Stat(p) } }
	// A nil file fails Stat with os.ErrInvalid on every host; Windows stats a closed file's dead handle.
	noFile := func(int) (*os.File, error) { return nil, nil } //nolint:nilnil // the nil file is the fault

	var flag int
	f, err := hostpath.OpenRegular(func(f int) (*os.File, error) { flag = f; return os.OpenFile(file, f, 0) }, stat(file))
	require.NoError(t, err)
	assert.Equal(t, os.O_RDONLY|syscall.O_NONBLOCK, flag, "the open cannot block on a FIFO")
	got, err := io.ReadAll(f)
	require.NoError(t, f.Close())
	require.NoError(t, err)
	assert.Equal(t, "held", string(got))

	for _, row := range []struct {
		name string
		open func(int) (*os.File, error)
		stat func() (fs.FileInfo, error)
		want error
	}{
		{"a directory", openPath(dir), stat(dir), hostpath.ErrNotRegularFile},
		{"a failed open of what is no regular file", refuse, stat(dir), hostpath.ErrNotRegularFile},
		{"a failed open of a regular file", refuse, stat(file), refused},
		{"a failed open the stat cannot judge", refuse, stat(filepath.Join(dir, "missing")), refused},
		{"a file whose stat fails", noFile, stat(file), os.ErrInvalid},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			f, err := hostpath.OpenRegular(row.open, row.stat)
			require.ErrorIs(t, err, row.want)
			assert.Nil(t, f)
		})
	}
}
