package snapshot_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/hostpath"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/snapshot"
)

// seedValidYS writes a document [snapshot.Marshal] made at path.
func seedValidYS(t *testing.T, path string) {
	t.Helper()
	s := testSchema(t)
	company := mustValidInstance(t, s, "Company", []any{"c1"},
		map[string]any{"id": "c1", "title": "Acme"})
	snap := buildSnapshot(t, s, company)

	data, err := snapshot.Marshal(t.Context(), snap)
	require.NoError(t, err, "seed: Marshal should not error")
	require.NoError(t, snapshot.WriteFile(path, data), "seed: WriteFile should not error")
}

func seedCorruptYS(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte("not valid json at all"), 0o600))
}

// detailOf returns the named detail of the first issue carrying code.
func detailOf(res diag.Result, code diag.Code, key string) (string, bool) {
	for issue := range res.Issues() {
		if issue.Code() != code {
			continue
		}
		for _, d := range issue.Details() {
			if d.Key == key {
				return d.Value, true
			}
		}
	}
	return "", false
}

// Each read sits between two checks, the last check follows the last file's read, and a name the scan skips
// makes none. So a cancellation at check n keeps the files whose second check came before n.
func TestScanDir_ACancellationStopsTheScanAndMarksNoFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	names := []string{"a.ys", "b.ys", "c.ys"}
	for _, name := range names {
		seedValidYS(t, filepath.Join(dir, name))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "z.txt"), nil, 0o600))
	checks := yammmtest.CountChecks(t.Context(), func(ctx context.Context) { _, _ = collectScanDir(t, ctx, dir) })
	require.Equal(t, 1+2*int64(len(names)), checks, "the checks the scan makes")
	for at := int64(1); at <= checks+1; at++ {
		entries, err := collectScanDir(t, yammmtest.NewCheckContext(t.Context(), at), dir)
		if at <= checks {
			require.ErrorIs(t, err, context.Canceled, "cancelled at check %d of %d", at, checks)
			assert.Len(t, entries, int((at-2)/2), "cancelled at check %d of %d", at, checks)
		} else {
			require.NoError(t, err, "cancelled after the scan")
			assert.Len(t, entries, len(names), "cancelled after the scan")
		}
		for _, entry := range entries {
			require.NoError(t, entry.Err, "cancelled at check %d: %s", at, entry.Name)
		}
	}
}

func TestScanDir_YieldsEachFileInNameOrderWithItsHeaderSizeAndTime(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, name := range []string{"c.ys", "a.ys", "b.ys"} {
		seedValidYS(t, filepath.Join(dir, name))
	}

	entries, err := collectScanDir(t, t.Context(), dir)
	require.NoError(t, err)
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name)
		require.NoError(t, entry.Err, entry.Name)
		assert.NotNil(t, entry.Header, entry.Name)
		assert.Equal(t, filepath.Join(dir, entry.Name), entry.Path, entry.Name)
		info, err := os.Stat(entry.Path)
		require.NoError(t, err)
		require.NotZero(t, info.Size(), "%s is empty, so the size check asserts nothing", entry.Name)
		require.False(t, info.ModTime().IsZero(), "%s has a zero mtime, so the time check asserts nothing", entry.Name)
		assert.Equal(t, info.Size(), entry.FileSize, entry.Name)
		assert.True(t, entry.ModTime.Equal(info.ModTime()), "%s: ModTime %v, want %v", entry.Name, entry.ModTime, info.ModTime())
	}
	assert.Equal(t, []string{"a.ys", "b.ys", "c.ys"}, names)
}

func TestScanDir_ACorruptFileIsReportedAndTheScanGoesOn(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	seedValidYS(t, filepath.Join(dir, "a.ys"))
	seedCorruptYS(t, filepath.Join(dir, "b.ys"))
	seedValidYS(t, filepath.Join(dir, "c.ys"))

	entries, err := collectScanDir(t, t.Context(), dir)
	require.NoError(t, err, "a file's error does not stop the scan")
	require.Len(t, entries, 3)
	require.NoError(t, entries[0].Err)
	assert.NotNil(t, entries[0].Header)
	require.NoError(t, entries[2].Err)
	assert.NotNil(t, entries[2].Header)

	corrupt := entries[1]
	assert.Equal(t, "b.ys", corrupt.Name)
	require.ErrorIs(t, corrupt.Err, diag.E_SNAPSHOT_MALFORMED)
	assert.Nil(t, corrupt.Header)
	info, err := os.Stat(corrupt.Path)
	require.NoError(t, err)
	assert.Equal(t, info.Size(), corrupt.FileSize, "the size of a file that did not parse")
	assert.True(t, corrupt.ModTime.Equal(info.ModTime()), "ModTime %v, want %v", corrupt.ModTime, info.ModTime())
}

func TestScanDir_AnUnopenableFileIsAFatalIOEntry(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a host and a user that permission bits bind")
	}
	dir := t.TempDir()
	seedValidYS(t, filepath.Join(dir, "ok.ys"))
	denied := filepath.Join(dir, "denied.ys")
	seedValidYS(t, denied)
	require.NoError(t, os.Chmod(denied, 0))
	t.Cleanup(func() { _ = os.Chmod(denied, 0o600) })

	entries, err := collectScanDir(t, t.Context(), dir)
	require.NoError(t, err, "a file's error does not stop the scan")
	require.Len(t, entries, 2)
	bad, ok := entries[0], entries[1]
	assert.Equal(t, "denied.ys", bad.Name)
	require.ErrorIs(t, bad.Err, diag.E_SNAPSHOT_IO)
	assert.True(t, diagtest.Failures(t, bad.Err).HasFatal(), "a file that does not open is Fatal")
	assert.Nil(t, bad.Header)
	require.NoError(t, ok.Err)
	assert.NotNil(t, ok.Header)
}

// The scan admits a dangling link, and its open fails.
func TestScanDir_ABrokenLinkIsAnIOEntryThatNamesItsCause(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	link := filepath.Join(dir, "broken.ys")
	if err := os.Symlink(filepath.Join(dir, "nothing-here"), link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	entries, err := collectScanDir(t, t.Context(), dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	entry := entries[0]
	require.ErrorIs(t, entry.Err, diag.E_SNAPSHOT_IO)
	assert.Nil(t, entry.Header)
	assert.Zero(t, entry.FileSize, "the size of a file that did not open")
	assert.True(t, entry.ModTime.IsZero(), "ModTime %v of a file that did not open", entry.ModTime)

	res := diagtest.Failures(t, entry.Err)
	assert.True(t, res.HasFatal())
	_, ok := detailOf(res, diag.E_SNAPSHOT_IO, diag.DetailKeyFilePath)
	assert.True(t, ok, "no %q detail: %s", diag.DetailKeyFilePath, res)
	detail, ok := detailOf(res, diag.E_SNAPSHOT_IO, diag.DetailKeyDetail)
	require.True(t, ok, "no %q detail: %s", diag.DetailKeyDetail, res)
	// The error's text differs by host, so the want is the errno a stat of the same link reports.
	_, statErr := os.Stat(link)
	var pathErr *fs.PathError
	require.ErrorAs(t, statErr, &pathErr)
	assert.Contains(t, detail, "broken.ys")
	assert.Contains(t, detail, pathErr.Err.Error())
}

// A target backdated a year under a link made now makes lstat and stat disagree; f.Stat answers for the file
// that was read.
func TestScanDir_FollowsALinkToARegularFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target := filepath.Join(dir, "target.dat")
	seedValidYS(t, target)
	backdated := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	require.NoError(t, os.Chtimes(target, backdated, backdated))
	if err := os.Symlink(target, filepath.Join(dir, "link.ys")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	entries, err := collectScanDir(t, t.Context(), dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	entry := entries[0]
	assert.Equal(t, "link.ys", entry.Name)
	require.NoError(t, entry.Err)
	info, err := os.Stat(target)
	require.NoError(t, err)
	assert.Equal(t, info.Size(), entry.FileSize, "the target's size")
	assert.True(t, entry.ModTime.Equal(backdated), "ModTime %v, want the target's %v", entry.ModTime, backdated)
}

func TestScanDir_ListsOnlyRegularYsFiles(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		files []string // written with a valid document; a name ending in a separator is a directory
		links map[string]string
		want  []string
	}{
		"an empty directory":               {},
		"no .ys file":                      {files: []string{"notes.txt", "README"}},
		"staging files alone":              {files: []string{"stale.ys.tmp", "another.ys" + snapshot.TmpSuffix}},
		"a staging file beside its target": {files: []string{"foo.ys", "foo.ys" + snapshot.TmpSuffix}, want: []string{"foo.ys"}},
		"a directory named .ys":            {files: []string{"bogus.ys/"}},
		"a link to a directory":            {files: []string{"real.ys", "subdir/"}, links: map[string]string{"link.ys": "subdir"}, want: []string{"real.ys"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for _, f := range c.files {
				if strings.HasSuffix(f, "/") {
					require.NoError(t, os.Mkdir(filepath.Join(dir, f), 0o750))
				} else {
					seedValidYS(t, filepath.Join(dir, f))
				}
			}
			for link, target := range c.links {
				if err := os.Symlink(filepath.Join(dir, target), filepath.Join(dir, link)); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
			}
			entries, err := collectScanDir(t, t.Context(), dir)
			require.NoError(t, err)
			var names []string
			for _, entry := range entries {
				names = append(names, entry.Name)
			}
			assert.Equal(t, c.want, names)
		})
	}
}

// A scan that opened the files after the first would report the denied ones.
func TestScanDir_AnEarlyBreakOpensNoFurtherFile(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a host and a user that permission bits bind")
	}
	dir := t.TempDir()
	seedValidYS(t, filepath.Join(dir, "aaa.ys"))
	for _, name := range []string{"b.ys", "c.ys", "d.ys"} {
		path := filepath.Join(dir, name)
		seedValidYS(t, path)
		require.NoError(t, os.Chmod(path, 0))
		t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	}

	var count int
	for entry, err := range snapshot.ScanDir(t.Context(), dir) {
		require.NoError(t, err)
		require.NoError(t, entry.Err, "the scan visits aaa.ys alone")
		count++
		break
	}
	assert.Equal(t, 1, count)
}

// An empty dir never reads the working directory.
func TestScanDir_AnEmptyOrMissingDirFailsAsNotExist(t *testing.T) {
	t.Parallel()
	for name, dir := range map[string]string{"empty": "", "missing": filepath.Join(t.TempDir(), "missing")} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			entries, err := collectScanDir(t, t.Context(), dir)
			assert.Empty(t, entries)
			require.ErrorIs(t, err, fs.ErrNotExist)
		})
	}
}

// Windows answers the read of a file as a missing path.
func TestScanDir_AFileOnThePathFailsAsNotADirectory(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "a.ys")
	seedValidYS(t, file)
	for name, dir := range map[string]string{
		"the file":        file,
		"under the file":  filepath.Join(file, "sub"),
		"deeper under it": filepath.Join(file, "sub", "deeper"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			entries, err := collectScanDir(t, t.Context(), dir)
			assert.Empty(t, entries)
			require.ErrorIs(t, err, hostpath.ErrNotDirectory)
			require.ErrorIs(t, err, syscall.ENOTDIR)
			require.NotErrorIs(t, err, fs.ErrNotExist)
			var pathErr *fs.PathError
			require.ErrorAs(t, err, &pathErr, "the refusal names the path it opened")
			assert.Equal(t, "open", pathErr.Op)
			assert.Equal(t, dir, pathErr.Path)
		})
	}
}

func TestScanDir_AnUnreadableDirectoryNamesItsCauseOnce(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a host and a user that permission bits bind")
	}
	dir := filepath.Join(t.TempDir(), "locked")
	require.NoError(t, os.Mkdir(dir, 0o700))
	// The parent's permission removes the empty directory, so the cleanup needs no mode restored.
	require.NoError(t, os.Chmod(dir, 0))
	_, err := collectScanDir(t, t.Context(), dir)
	var pathErr *fs.PathError
	require.ErrorAs(t, err, &pathErr)
	assert.Equal(t, dir, pathErr.Path)
	require.ErrorIs(t, err, fs.ErrPermission)
	var inner *fs.PathError
	assert.NotErrorAs(t, pathErr.Err, &inner, "the cause wraps a second path: %v", err)
}

func TestScanDir_ADirectoryErrorNamesTheDirOnceAsPassed(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "a.ys")
	require.NoError(t, os.WriteFile(file, []byte("x"), 0o600))
	sep := string(filepath.Separator)
	for name, dir := range map[string]string{
		"missing":                  filepath.Join(t.TempDir(), "missing"),
		"a file in directory form": file + sep + "." + sep,
		"under a file":             file + sep + "under",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := collectScanDir(t, t.Context(), dir)
			var pathErr *fs.PathError
			require.ErrorAs(t, err, &pathErr)
			assert.Equal(t, "open", pathErr.Op)
			assert.Equal(t, dir, pathErr.Path)
			assert.Equal(t, 1, strings.Count(err.Error(), filepath.Clean(dir)), err.Error())
			var inner *fs.PathError
			assert.NotErrorAs(t, pathErr.Err, &inner, "the cause wraps a second path: %v", err)
		})
	}
}

func TestScanDir_ReadsTheDirectoryItsPathsName(t *testing.T) {
	t.Parallel()
	dir := linkedFixture(t)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "only_text.ys"), []byte("not a snapshot"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "real", "deep", "only_kernel.ys"), []byte("not a snapshot"), 0o600))
	sep := string(filepath.Separator)
	scanned := dir + sep + "link" + sep + ".."
	var names []string
	for entry, err := range snapshot.ScanDir(t.Context(), scanned) {
		require.NoError(t, err)
		names = append(names, entry.Name)
		assert.Equal(t, filepath.Join(scanned, entry.Name), entry.Path, entry.Name)
		require.NotErrorIs(t, entry.Err, diag.E_SNAPSHOT_IO, "%s could not be opened", entry.Name)
	}
	assert.Equal(t, []string{"only_text.ys"}, names, "ScanDir(%s) lists the directory beside the link", scanned)
}

// The scan lists where WriteFile writes, and each yielded Path is absolute, so it opens from any working
// directory.
func TestScanDir_ClimbsFromTheWorkingDirectoryAsSpelled(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{filepath.Join("phys", "inner"), filepath.Join("phys", "snaps"), filepath.Join("logical", "snaps")} {
		require.NoError(t, os.MkdirAll(filepath.Join(root, d), 0o750))
	}
	require.NoError(t, os.WriteFile(filepath.Join(root, "logical", "snaps", "logical.ys"), []byte("x"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "phys", "snaps", "phys.ys"), []byte("x"), 0o600))
	cwd := filepath.Join(root, "logical", "cwd")
	if err := os.Symlink(filepath.Join(root, "phys", "inner"), cwd); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	t.Chdir(cwd)
	var paths []string
	for entry, err := range snapshot.ScanDir(t.Context(), filepath.Join("..", "snaps")) {
		require.NoError(t, err)
		paths = append(paths, entry.Path)
	}
	want := filepath.Join(root, "logical", "snaps", "logical.ys")
	require.Len(t, paths, 1, "ScanDir(../snaps) yields %q", paths)
	assert.True(t, filepath.IsAbs(paths[0]), "ScanDir(../snaps) yields %q, want an absolute path", paths[0])
	got, err := os.Stat(paths[0])
	require.NoError(t, err)
	wantInfo, err := os.Stat(want)
	require.NoError(t, err)
	assert.True(t, os.SameFile(got, wantInfo), "ScanDir(../snaps) yields %q, want %s", paths[0], want)
}
