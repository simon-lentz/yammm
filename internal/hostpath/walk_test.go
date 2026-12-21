package hostpath_test

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/hostpath"
)

func TestLinkWalk_FollowsAChainToTheFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a, b, c := filepath.Join(dir, "a"), filepath.Join(dir, "b"), filepath.Join(dir, "c")
	require.NoError(t, os.WriteFile(c, []byte("content"), 0o600))
	symlink(t, "b", a)
	symlink(t, "c", b)
	w, err := hostpath.WalkLinks(a)
	require.NoError(t, err)
	defer w.Close()
	for _, next := range []string{b, c} {
		info, err := w.Lstat()
		require.NoError(t, err)
		require.NotZero(t, info.Mode()&fs.ModeSymlink, "%s is a link", w.Name())
		require.NoError(t, w.Follow())
		assert.Equal(t, next, w.Name())
	}
	info, err := w.Lstat()
	require.NoError(t, err)
	assert.True(t, info.Mode().IsRegular())
	assert.Equal(t, []string{a, b, c}, w.Names())
	_, _, ok := w.Descriptor()
	assert.False(t, ok)
	f, err := w.OpenFile(os.O_RDONLY)
	require.NoError(t, err)
	defer f.Close()
	got, err := io.ReadAll(f)
	require.NoError(t, err)
	assert.Equal(t, "content", string(got))
}

// The kernel follows a link named in directory form, so its base name alone would name the link itself.
func TestLinkWalk_LooksUpADirectoryFormByItsSpelling(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs elevation on Windows")
	}
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "real"), 0o750))
	link := filepath.Join(dir, "dl")
	symlink(t, "real", link)
	w, err := hostpath.WalkLinks(link + string(filepath.Separator))
	require.NoError(t, err)
	info, err := w.Lstat()
	require.NoError(t, err)
	assert.True(t, info.IsDir(), "the walk reaches the directory the link names")
	f, err := w.OpenFile(os.O_RDONLY)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	_, err = w.Stage(0o600, func(token string) string { return token })
	require.ErrorIs(t, err, syscall.EISDIR)
}

func TestLinkWalk_StageHandsItsDirectoryToTheStagingFile(t *testing.T) {
	t.Parallel()
	target := filepath.Join(t.TempDir(), "x.ys")
	w, err := hostpath.WalkLinks(target)
	require.NoError(t, err)
	s, err := w.Stage(0o600, func(token string) string { return "x." + token + ".tmp" })
	require.NoError(t, err)
	w.Close()
	_, err = s.File.WriteString("new")
	require.NoError(t, err)
	require.NoError(t, s.File.Close())
	require.NoError(t, s.Commit(), "Commit after the walk's Close")
	got, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, "new", string(got))
}

func TestLinkWalk_StageOnAnEndedWalkPanics(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(*testing.T, *hostpath.LinkWalk){
		"after Stage": func(t *testing.T, w *hostpath.LinkWalk) {
			t.Helper()
			s, err := w.Stage(0o600, func(token string) string { return token })
			require.NoError(t, err)
			s.Discard()
		},
		"after Close": func(_ *testing.T, w *hostpath.LinkWalk) { w.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w, err := hostpath.WalkLinks(filepath.Join(t.TempDir(), "x.ys"))
			require.NoError(t, err)
			end(t, w)
			assert.PanicsWithValue(t, "hostpath: LinkWalk.Stage after Close", func() {
				_, _ = w.Stage(0o600, func(token string) string { return token })
			})
		})
	}
}

func TestLinkWalk_LstatAgreesWithTheOS(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := func(name string) string { return filepath.Join(dir, name) }
	require.NoError(t, os.WriteFile(path("file"), []byte("12345"), 0o600))
	for name, mode := range map[string]fs.FileMode{"setuid": fs.ModeSetuid | 0o755, "setgid": fs.ModeSetgid | 0o755} {
		require.NoError(t, os.WriteFile(path(name), nil, 0o600))
		require.NoError(t, os.Chmod(path(name), mode))
	}
	for name, mode := range map[string]fs.FileMode{"dir": 0o750, "sticky": fs.ModeSticky | 0o777, "setgid_dir": fs.ModeSetgid | 0o750} {
		require.NoError(t, os.Mkdir(path(name), 0o700))
		require.NoError(t, os.Chmod(path(name), mode))
	}
	names := []string{path("file"), path("setuid"), path("setgid"), path("dir"), path("sticky"), path("setgid_dir")}
	if err := os.Symlink("file", path("link")); err == nil {
		names = append(names, path("link"))
	}
	if runtime.GOOS != "windows" {
		names = append(names, "/dev/null")
	}
	for _, block := range []string{"/dev/disk0", "/dev/vda", "/dev/sda", "/dev/loop0"} {
		if _, err := os.Lstat(block); err == nil {
			names = append(names, block)
			break
		}
	}
	for _, name := range names {
		t.Run(strings.TrimPrefix(name, dir), func(t *testing.T) {
			t.Parallel()
			want, err := os.Lstat(name)
			require.NoError(t, err)
			w, err := hostpath.WalkLinks(name)
			require.NoError(t, err)
			got, err := w.Lstat()
			w.Close()
			require.NoError(t, err)
			assert.Equal(t, want.Name(), got.Name())
			assert.Equal(t, want.Mode(), got.Mode())
			assert.Equal(t, want.Size(), got.Size())
			assert.Equal(t, want.IsDir(), got.IsDir())
			assert.True(t, want.ModTime().Equal(got.ModTime()), "mod time %v, want %v", got.ModTime(), want.ModTime())
		})
	}
}

// The next open may reuse the number of the descriptor the first Close freed.
func TestLinkWalk_ASecondCloseReleasesNothing(t *testing.T) {
	// Not parallel: a parallel test's open would take the freed descriptor first.
	dir := t.TempDir()
	w, err := hostpath.WalkLinks(filepath.Join(dir, "x.ys"))
	require.NoError(t, err)
	w.Close()
	f, err := os.Create(filepath.Join(dir, "after"))
	require.NoError(t, err)
	defer f.Close()
	w.Close()
	_, err = f.WriteString("still open")
	assert.NoError(t, err, "a second Close released the next open's descriptor")
}

// Windows answers a lookup under the cycle as missing and refuses only the cyclic element, so the walk's
// first stat alone does not see the cycle.
func TestLinkWalk_RefusesACycleInADirectory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Symlink("d2", filepath.Join(dir, "d1")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	require.NoError(t, os.Symlink("d1", filepath.Join(dir, "d2")))
	link := filepath.Join(dir, "to-cycle")
	require.NoError(t, os.Symlink(filepath.Join("d1", "snap.ys"), link))
	deep := filepath.Join(dir, "to-deep")
	require.NoError(t, os.Symlink(filepath.Join("d1", "sub", "snap.ys"), deep))
	require.NoError(t, os.Symlink(filepath.Join("d1", "y"), filepath.Join(dir, "mid")))
	// walkToFile walks the links at p to the first element that is no link, and returns the error that ends
	// the walk early.
	walkToFile := func(p string) error {
		w, err := hostpath.WalkLinks(p)
		if err != nil {
			return err
		}
		defer w.Close()
		for {
			info, err := w.Lstat()
			if err != nil {
				return err
			}
			if info.Mode()&fs.ModeSymlink == 0 {
				return nil
			}
			if err := w.Follow(); err != nil {
				return err
			}
		}
	}
	for _, p := range []string{
		filepath.Join(dir, "d1", "snap.ys"), filepath.Join(dir, "d1", "sub", "snap.ys"),
		link, deep, filepath.Join(dir, "mid", "snap.ys"),
	} {
		assert.ErrorIs(t, walkToFile(p), syscall.ELOOP, p)
	}
}

// The link passes the walk's first stat and is rewritten before Follow, so the refusal comes from the
// target's directory.
func TestLinkWalk_FollowRefusesALinkRewrittenIntoACycle(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "f"), nil, 0o600))
	link := filepath.Join(dir, "L")
	symlink(t, "f", link)
	w, err := hostpath.WalkLinks(link)
	require.NoError(t, err)
	defer w.Close()
	require.NoError(t, os.Symlink("d2", filepath.Join(dir, "d1")))
	require.NoError(t, os.Symlink("d1", filepath.Join(dir, "d2")))
	require.NoError(t, os.Remove(link))
	require.NoError(t, os.Symlink(filepath.Join("d1", "snap.ys"), link))
	err = w.Follow()
	require.ErrorIs(t, err, syscall.ELOOP)
	assert.Equal(t, filepath.Join(dir, "d1", "snap.ys"), w.Name())
	var pe *fs.PathError
	require.ErrorAs(t, err, &pe)
	assert.Equal(t, w.Name(), pe.Path)
}

func TestLinkWalk_ReportsADirectoryItCannotSearch(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a Unix directory mode the process obeys")
	}
	locked := filepath.Join(t.TempDir(), "locked")
	require.NoError(t, os.MkdirAll(filepath.Join(locked, "sub"), 0o700))
	require.NoError(t, os.Chmod(locked, 0o000))
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) }) //nolint:gosec // restoring the test's own directory
	// Linux opens locked itself with O_PATH, so only a directory under it fails the open.
	for _, p := range []string{filepath.Join(locked, "x.ys"), filepath.Join(locked, "sub", "x.ys")} {
		w, err := hostpath.WalkLinks(p)
		require.NoError(t, err, p)
		_, err = w.Lstat()
		require.ErrorIs(t, err, fs.ErrPermission, p)
		_, err = w.OpenFile(os.O_RDONLY)
		require.ErrorIs(t, err, fs.ErrPermission, p)
		require.ErrorIs(t, w.Follow(), fs.ErrPermission, p)
		_, err = w.Stage(0o600, func(token string) string { return token })
		require.ErrorIs(t, err, fs.ErrPermission, p)
		w.Close()
	}
}

func TestWalkLinks_RefusesWhatTheKernelRefuses(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows answers neither ELOOP nor ENAMETOOLONG")
	}
	dir := t.TempDir()
	symlink(t, "loop", filepath.Join(dir, "loop"))
	for p, want := range map[string]error{
		filepath.Join(dir, "loop"):                   syscall.ELOOP,
		filepath.Join(dir, "loop", "x.ys"):           syscall.ELOOP,
		filepath.Join(dir, strings.Repeat("n", 300)): syscall.ENAMETOOLONG,
	} {
		_, err := hostpath.WalkLinks(p)
		assert.ErrorIs(t, err, want, p)
	}
}
