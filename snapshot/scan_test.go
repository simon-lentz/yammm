package snapshot_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/hostpath"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/snapshot"
)

// seedValidYS writes a document [snapshot.Marshal] made at path and returns the path.
func seedValidYS(t *testing.T, path string) {
	t.Helper()
	s := testSchema(t)
	company := mustValidInstance(t, s, "Company", []any{"c1"},
		map[string]any{"id": "c1", "title": "Acme"})
	snap := buildSnapshot(t, s, company)

	data, err := snapshot.Marshal(context.Background(), snap)
	require.NoError(t, err, "seed: Marshal should not error")
	require.NoError(t, snapshot.WriteFile(path, data), "seed: WriteFile should not error")
}

func seedCorruptYS(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte("not valid json at all"), 0o600))
}

// collectScanDir drains the iterator into its entries and the error that stopped it.
func collectScanDir(ctx context.Context, dir string) (entries []snapshot.ScanEntry, trailingErr error) {
	for entry, err := range snapshot.ScanDir(ctx, dir) {
		if err != nil {
			trailingErr = err
			return
		}
		entries = append(entries, entry)
	}
	return
}

// Each read sits between two checks, the last check follows the last file's read, and a name the scan skips
// makes none.
func TestScanDir_ACancellationStopsTheScanAndMarksNoFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	names := []string{"a.ys", "b.ys", "c.ys"}
	for _, name := range names {
		seedValidYS(t, filepath.Join(dir, name))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "z.txt"), nil, 0o600))
	checks := yammmtest.CountChecks(t.Context(), func(ctx context.Context) { _, _ = collectScanDir(ctx, dir) })
	if want := 1 + 2*int64(len(names)); checks != want {
		t.Fatalf("the scan makes %d checks, want %d", checks, want)
	}
	for at := int64(1); at <= checks+1; at++ {
		entries, err := collectScanDir(yammmtest.NewCheckContext(t.Context(), at), dir)
		switch {
		case at <= checks && !errors.Is(err, context.Canceled):
			t.Errorf("cancelled at check %d of %d: %d entries beside %v, want context.Canceled", at, checks, len(entries), err)
		case at == checks && len(entries) != len(names)-1:
			t.Errorf("cancelled at the last check: %d entries, want the last file's dropped", len(entries))
		case at > checks && (err != nil || len(entries) != len(names)):
			t.Errorf("cancelled after the scan: %d entries beside %v, want every file and no error", len(entries), err)
		}
		for _, entry := range entries {
			if entry.Err != nil {
				t.Errorf("cancelled at check %d: %s reads as %v", at, entry.Name, entry.Err)
			}
		}
	}
}

// An empty dir never reads the working directory.
func TestScanDir_EmptyDirFailsAsAMissingDirectory(t *testing.T) {
	entries, err := collectScanDir(context.Background(), "")
	assert.Empty(t, entries)
	require.ErrorIs(t, err, fs.ErrNotExist)
}

// Windows answers the read as a missing path.
func TestScanDir_ARegularFileFailsAsNotADirectory(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a.ys")
	seedValidYS(t, file)

	entries, err := collectScanDir(t.Context(), file)
	assert.Empty(t, entries)
	require.ErrorIs(t, err, hostpath.ErrNotDirectory)
	require.ErrorIs(t, err, syscall.ENOTDIR)
	require.NotErrorIs(t, err, fs.ErrNotExist)
	var pathErr *fs.PathError
	require.ErrorAs(t, err, &pathErr, "the refusal names the path it opened")
	assert.Equal(t, "open", pathErr.Op)
	assert.Equal(t, file, pathErr.Path)
}

func TestScanDir_APathUnderARegularFileFailsAsNotADirectory(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a.ys")
	seedValidYS(t, file)

	for _, dir := range []string{filepath.Join(file, "sub"), filepath.Join(file, "sub", "deeper")} {
		entries, err := collectScanDir(t.Context(), dir)
		assert.Empty(t, entries, dir)
		require.ErrorIs(t, err, hostpath.ErrNotDirectory, dir)
		require.ErrorIs(t, err, syscall.ENOTDIR, dir)
		assert.NotErrorIs(t, err, fs.ErrNotExist, dir)
	}
}

func TestScanDir_HappyPath(t *testing.T) {
	dir := t.TempDir()
	seedValidYS(t, filepath.Join(dir, "a.ys"))
	seedValidYS(t, filepath.Join(dir, "b.ys"))
	seedValidYS(t, filepath.Join(dir, "c.ys"))

	entries, err := collectScanDir(context.Background(), dir)
	require.NoError(t, err, "happy path should not yield iterator error")
	require.Len(t, entries, 3, "should yield exactly the three valid files")

	for _, entry := range entries {
		require.NoError(t, entry.Err, "%s: expected OK result", entry.Name)
		assert.NotNil(t, entry.Header, "%s: expected non-nil Header", entry.Name)
		assert.NotEmpty(t, entry.Name, "Name must be populated on every yield")
		assert.Equal(t, filepath.Join(dir, entry.Name), entry.Path,
			"Path must equal filepath.Join(dir, Name) on every yield")
	}
}

func TestScanDir_EmptyDirectory(t *testing.T) {
	dir := t.TempDir()

	entries, err := collectScanDir(context.Background(), dir)
	require.NoError(t, err, "empty dir should yield no iterator error")
	assert.Empty(t, entries, "empty directory yields no entries")
}

func TestScanDir_NoYsFiles(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "README"), []byte("x"), 0o600))

	entries, err := collectScanDir(context.Background(), dir)
	require.NoError(t, err)
	assert.Empty(t, entries, "directory with no .ys files yields no entries")
}

func TestScanDir_OnlyTmpFiles(t *testing.T) {
	// Written directly, since a WriteFile that succeeds renames its staging file away.
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "stale.ys.tmp"), []byte("junk"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "another.ys.tmp"), []byte("junk"), 0o600))

	entries, err := collectScanDir(context.Background(), dir)
	require.NoError(t, err)
	assert.Empty(t, entries, "*.ys.tmp files must be skipped")
}

func TestScanDir_SkipsSubdirectoriesNamedLikeYsFiles(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "bogus.ys"), 0o750))

	entries, err := collectScanDir(context.Background(), dir)
	require.NoError(t, err)
	assert.Empty(t, entries, "directories matching .ys should be skipped, not opened")
}

func TestScanDir_DirectoryDoesNotExist(t *testing.T) {
	var got []snapshot.ScanEntry
	var trailingEntry snapshot.ScanEntry
	var trailingErr error
	for entry, err := range snapshot.ScanDir(context.Background(), "/does/not/exist/yammm-scan-test") {
		if err != nil {
			trailingEntry = entry
			trailingErr = err
			continue
		}
		got = append(got, entry)
	}

	require.Error(t, trailingErr, "nonexistent dir should surface as iterator-level error")
	require.ErrorIs(t, trailingErr, fs.ErrNotExist,
		"iterator error should wrap fs.ErrNotExist")
	assert.Empty(t, got, "no per-file entries should yield")
	assert.Equal(t, snapshot.ScanEntry{}, trailingEntry,
		"zero-value ScanEntry must accompany dir-level error pair")
}

func TestScanDir_PathIsFileNotDirectory(t *testing.T) {
	dir := t.TempDir()
	asFile := filepath.Join(dir, "not-a-dir")
	require.NoError(t, os.WriteFile(asFile, []byte("x"), 0o600))

	var trailingErr error
	var trailingEntry snapshot.ScanEntry
	for entry, err := range snapshot.ScanDir(context.Background(), asFile) {
		if err != nil {
			trailingEntry = entry
			trailingErr = err
			continue
		}
		t.Fatalf("unexpected per-file yield for file-as-dir: %+v", entry)
	}

	require.Error(t, trailingErr, "file-as-dir should surface as iterator-level error")
	assert.Equal(t, snapshot.ScanEntry{}, trailingEntry,
		"zero-value ScanEntry must accompany dir-level error pair")
}

func TestScanDir_CorruptFileAmongValid(t *testing.T) {
	dir := t.TempDir()
	seedValidYS(t, filepath.Join(dir, "a.ys"))
	seedCorruptYS(t, filepath.Join(dir, "b.ys"))
	seedValidYS(t, filepath.Join(dir, "c.ys"))

	entries, err := collectScanDir(context.Background(), dir)
	require.NoError(t, err, "per-file errors must NOT bubble as iterator errors")
	require.Len(t, entries, 3)

	byName := map[string]snapshot.ScanEntry{}
	for _, e := range entries {
		byName[e.Name] = e
	}

	require.NoError(t, byName["a.ys"].Err, "a.ys should parse cleanly")
	assert.NotNil(t, byName["a.ys"].Header)

	corrupt := byName["b.ys"]
	require.Error(t, corrupt.Err, "b.ys should report an error")
	assert.Nil(t, corrupt.Header, "corrupt entry must have Header==nil")

	require.ErrorIs(t, corrupt.Err, diag.E_SNAPSHOT_MALFORMED, "corrupt file should surface E_SNAPSHOT_MALFORMED")

	require.NoError(t, byName["c.ys"].Err, "c.ys should parse cleanly")
	assert.NotNil(t, byName["c.ys"].Header)
}

func TestScanDir_PerFileIOFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod(0) permission semantics differ on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root bypasses file-mode 0 permission check; run as non-root")
	}

	dir := t.TempDir()
	seedValidYS(t, filepath.Join(dir, "ok.ys"))
	denied := filepath.Join(dir, "denied.ys")
	seedValidYS(t, denied)
	require.NoError(t, os.Chmod(denied, 0), "strip permissions on denied.ys")
	t.Cleanup(func() { _ = os.Chmod(denied, 0o600) })

	entries, err := collectScanDir(context.Background(), dir)
	require.NoError(t, err, "per-file IO error must NOT bubble as iterator error")
	require.Len(t, entries, 2, "iteration must continue past the denied file")

	byName := map[string]snapshot.ScanEntry{}
	for _, e := range entries {
		byName[e.Name] = e
	}

	ok := byName["ok.ys"]
	require.NoError(t, ok.Err, "ok.ys should succeed")
	assert.NotNil(t, ok.Header)

	bad := byName["denied.ys"]
	require.Error(t, bad.Err, "denied.ys should report Fatal E_SNAPSHOT_IO")
	assert.Nil(t, bad.Header, "denied entry must have Header==nil")
	assert.True(t, diagtest.Failures(t, bad.Err).HasFatal(), "open-denied must be Fatal, not Error")
	assert.ErrorIs(t, bad.Err, diag.E_SNAPSHOT_IO, "denied file should surface E_SNAPSHOT_IO")
}

func TestScanDir_ContextCancelledMidIteration(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.ys", "b.ys", "c.ys", "d.ys"} {
		seedValidYS(t, filepath.Join(dir, name))
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var received []snapshot.ScanEntry
	var trailingErr error
	var consumed int
	for entry, err := range snapshot.ScanDir(ctx, dir) {
		if err != nil {
			trailingErr = err
			break
		}
		received = append(received, entry)
		consumed++
		if consumed == 2 {
			cancel()
		}
	}

	require.Error(t, trailingErr, "cancellation should yield a trailing iterator error")
	require.ErrorIs(t, trailingErr, context.Canceled,
		"trailing error should be context.Canceled")
	assert.Len(t, received, 2, "only the files consumed before cancel should be received")
}

func TestScanDir_ContextAlreadyCancelledAtEntry(t *testing.T) {
	dir := t.TempDir()
	seedValidYS(t, filepath.Join(dir, "a.ys"))
	seedValidYS(t, filepath.Join(dir, "b.ys"))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var received []snapshot.ScanEntry
	var trailingErr error
	for entry, err := range snapshot.ScanDir(ctx, dir) {
		if err != nil {
			trailingErr = err
			break
		}
		received = append(received, entry)
	}

	require.Error(t, trailingErr)
	require.ErrorIs(t, trailingErr, context.Canceled)
	assert.Empty(t, received, "already-cancelled ctx should skip os.ReadDir and yield no files")
}

func TestScanDir_CtxCancelBeatsPerFileIOError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod(0) permission semantics differ on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root bypasses file-mode 0 permission check; run as non-root")
	}

	dir := t.TempDir()
	denied := filepath.Join(dir, "denied.ys")
	seedValidYS(t, denied)
	require.NoError(t, os.Chmod(denied, 0))
	t.Cleanup(func() { _ = os.Chmod(denied, 0o600) })

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var entryReceived bool
	var trailingErr error
	for entry, err := range snapshot.ScanDir(ctx, dir) {
		if err != nil {
			trailingErr = err
			assert.Equal(t, snapshot.ScanEntry{}, entry,
				"cancellation yield must carry zero-value ScanEntry, not a Fatal-E_SNAPSHOT_IO entry")
			break
		}
		entryReceived = true
	}

	require.Error(t, trailingErr, "cancellation must win over per-file error")
	require.ErrorIs(t, trailingErr, context.Canceled)
	assert.False(t, entryReceived, "denied.ys must not be yielded as a ScanEntry when ctx is cancelled")
}

func TestScanDir_EarlyBreakDoesNotParseRemainingFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod(0) permission semantics differ on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root bypasses file-mode 0 permission check; run as non-root")
	}

	// A scan that opened the files after the first would report the denied ones.
	dir := t.TempDir()
	// aaa.ys sorts first.
	seedValidYS(t, filepath.Join(dir, "aaa.ys"))
	for _, name := range []string{"b.ys", "c.ys", "d.ys"} {
		path := filepath.Join(dir, name)
		seedValidYS(t, path)
		require.NoError(t, os.Chmod(path, 0))
		p := path
		t.Cleanup(func() { _ = os.Chmod(p, 0o600) })
	}

	var count int
	for entry, err := range snapshot.ScanDir(context.Background(), dir) {
		require.NoError(t, err)
		assert.NoError(t, entry.Err,
			"early-break path should only visit readable aaa.ys")
		count++
		break
	}
	assert.Equal(t, 1, count, "early break must short-circuit iteration before remaining files are opened")
}

func TestScanDir_SkipsAStagingFileBesideItsTarget(t *testing.T) {
	dir := t.TempDir()
	seedValidYS(t, filepath.Join(dir, "foo.ys"))
	require.NoError(t, os.WriteFile(
		filepath.Join(dir, "foo.ys"+snapshot.TmpSuffix), []byte("stale"), 0o600,
	))

	entries, err := collectScanDir(context.Background(), dir)
	require.NoError(t, err)
	require.Len(t, entries, 1, "expected exactly foo.ys, not the sibling .tmp staging file")
	assert.Equal(t, "foo.ys", entries[0].Name)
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
	_, err := collectScanDir(t.Context(), dir)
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
	for _, dir := range []string{
		filepath.Join(t.TempDir(), "missing"),
		file + string(filepath.Separator) + "." + string(filepath.Separator),
		file + string(filepath.Separator) + "under",
	} {
		_, err := collectScanDir(t.Context(), dir)
		var pathErr *fs.PathError
		require.ErrorAs(t, err, &pathErr, dir)
		assert.Equal(t, "open", pathErr.Op, dir)
		assert.Equal(t, dir, pathErr.Path, dir)
		assert.Equal(t, 1, strings.Count(err.Error(), filepath.Clean(dir)), "%s: %v", dir, err)
		var inner *fs.PathError
		assert.NotErrorAs(t, pathErr.Err, &inner, "%s: the cause wraps a second path: %v", dir, err)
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
