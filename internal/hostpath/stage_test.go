package hostpath_test

import (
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

// darwin counts a link's body and the rest of the path against MAXPATHLEN, so a link of 1,014 bytes leaves
// room for "/x.dat" and none for a longer staging name.
func TestStage_ReplacesAFileReachedThroughALongLink(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the link needs a Unix kernel's MAXPATHLEN arithmetic")
	}
	dir := t.TempDir()
	link := filepath.Join(dir, "L")
	symlink(t, strings.Repeat("./", 507), link)
	target := filepath.Join(link, "x.dat")
	require.NoError(t, os.WriteFile(target, []byte("old"), 0o600), "the target itself must be reachable")

	stage, err := hostpath.Stage(target, 0o600, func(token string) string { return ".yammm-" + token + ".tmp" })
	require.NoError(t, err)
	defer stage.Discard()
	_, err = stage.File.WriteString("new")
	require.NoError(t, err)
	require.NoError(t, stage.File.Close())
	require.NoError(t, stage.Commit())
	got, err := os.ReadFile(filepath.Join(dir, "x.dat"))
	require.NoError(t, err)
	assert.Equal(t, "new", string(got))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 2, "the link and the file alone")
}

// A rename needs write and search on the directory, never read.
func TestStage_ReplacesAFileInADirectoryThatCannotBeListed(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a Unix directory mode the process obeys")
	}
	dir := filepath.Join(t.TempDir(), "d")
	require.NoError(t, os.Mkdir(dir, 0o750))
	target := filepath.Join(dir, "x.dat")
	require.NoError(t, os.WriteFile(target, nil, 0o600))
	require.NoError(t, os.Chmod(dir, 0o300))       //nolint:gosec // a directory the process may write and enter but not list
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // restoring the test's own directory
	stage, err := hostpath.Stage(target, 0o600, func(token string) string { return ".s-" + token + ".tmp" })
	require.NoError(t, err)
	defer stage.Discard()
	_, err = stage.File.WriteString("new")
	require.NoError(t, err)
	require.NoError(t, stage.File.Close())
	require.NoError(t, stage.Commit())
	got, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, "new", string(got))
}

// A caller writes every byte before any chmod, so a wider mode would publish them.
func TestStage_CreatesTheFileAtItsMode(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps no Unix permission bits")
	}
	for _, perm := range []fs.FileMode{0o600, 0o640} {
		stage, err := hostpath.Stage(filepath.Join(t.TempDir(), "x.dat"), perm, func(token string) string { return ".s-" + token + ".tmp" })
		require.NoError(t, err)
		info, err := stage.File.Stat()
		stage.Discard()
		require.NoError(t, err)
		assert.Zero(t, info.Mode().Perm()&^perm, "Stage(%v) created mode %v", perm, info.Mode().Perm())
	}
}

// A cleaned join cancels "l/.." on the text, where the kernel takes the parent of the directory l reaches.
func TestStage_NamesTheStagingFileInTheTextTheKernelWalks(t *testing.T) {
	t.Parallel()
	sep := string(filepath.Separator)
	base := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(base, "real", "deep"), 0o750))
	link := filepath.Join(base, "l")
	symlink(t, filepath.Join("real", "deep"), link)
	stage, err := hostpath.Stage(link+sep+".."+sep+"x.dat", 0o600, func(token string) string { return "s" + token })
	require.NoError(t, err)
	defer stage.Discard()
	name := filepath.Base(stage.File.Name())
	assert.Equal(t, link+sep+".."+sep+name, stage.File.Name())
	if runtime.GOOS == "windows" {
		return
	}
	_, err = os.Stat(filepath.Join(base, "real", name))
	require.NoError(t, err, "the staging file lies in the directory the kernel reaches")
	if os.Geteuid() == 0 {
		return
	}
	// The root's own name ends in a separator.
	_, err = hostpath.Stage(sep+"x.dat", 0o600, func(string) string { return "yammm-stage-probe" })
	var pe *fs.PathError
	require.ErrorAs(t, err, &pe)
	assert.Equal(t, sep+"yammm-stage-probe", pe.Path)
}

func TestStage_TriesAnotherNameWhileOneIsTaken(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target := filepath.Join(dir, "x.dat")
	taken := filepath.Join(dir, ".taken.tmp")
	require.NoError(t, os.WriteFile(taken, []byte("another writer's"), 0o600))
	first := true
	stage, err := hostpath.Stage(target, 0o600, func(token string) string {
		if first {
			first = false
			return ".taken.tmp"
		}
		return ".s-" + token + ".tmp"
	})
	require.NoError(t, err)
	stage.Discard()

	_, err = hostpath.Stage(target, 0o600, func(string) string { return ".taken.tmp" })
	var pe *fs.PathError
	require.ErrorAs(t, err, &pe)
	require.ErrorIs(t, err, fs.ErrExist)
	assert.Equal(t, target, pe.Path)
	// A caller that names its operand can drop the target the error names.
	assert.NotContains(t, pe.Err.Error(), target)
	got, err := os.ReadFile(taken)
	require.NoError(t, err)
	assert.Equal(t, "another writer's", string(got))
}

// A descriptor opened after the Commit may reuse the directory's number.
func TestStage_DiscardAfterACommitReleasesNothingAgain(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	stage, err := hostpath.Stage(filepath.Join(dir, "x.dat"), 0o600, func(token string) string { return ".s-" + token + ".tmp" })
	require.NoError(t, err)
	require.NoError(t, stage.File.Close())
	require.NoError(t, stage.Commit())
	later, err := os.Open(filepath.Join(dir, "x.dat"))
	require.NoError(t, err)
	defer later.Close()
	stage.Discard()
	_, err = later.Stat()
	require.NoError(t, err, "a file opened after the Commit is still open")
	_, err = os.Stat(filepath.Join(dir, "x.dat"))
	assert.NoError(t, err, "Discard after a Commit leaves the target")
}

// Not parallel, so no other test's descriptor enters the count.
func TestStage_ARefusedStageHoldsNoDescriptor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows lists no open descriptors")
	}
	dir := t.TempDir()
	refused := func() {
		_, err := hostpath.Stage(filepath.Join(dir, "x.dat"), 0o600, func(string) string { return "no" + string(filepath.Separator) + "such" })
		require.Error(t, err, "Stage under a missing directory")
	}
	// Names alone: os.ReadDir stats each entry, and one closed after the listing fails it with EBADF.
	openDescriptors := func() int {
		d, err := os.Open("/dev/fd")
		require.NoError(t, err)
		defer d.Close()
		names, err := d.Readdirnames(-1)
		require.NoError(t, err)
		return len(names)
	}
	refused() // the first call's one-time descriptors are not the count
	before := openDescriptors()
	for range 5 {
		refused()
	}
	assert.LessOrEqual(t, openDescriptors(), before, "five refused Stages left descriptors open")
}

// A target in directory form must not be staged under the element's own name.
func TestStage_ATargetInDirectoryFormIsRefused(t *testing.T) {
	t.Parallel()
	for _, form := range []string{string(filepath.Separator), string(filepath.Separator) + "."} {
		t.Run(form, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			sub := filepath.Join(dir, "sub")
			require.NoError(t, os.Mkdir(sub, 0o750))
			stage, err := hostpath.Stage(sub+form, 0o600, func(token string) string { return "s" + token })
			if err == nil {
				stage.Discard()
			}
			require.ErrorIs(t, err, syscall.EISDIR)
			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			assert.Len(t, entries, 1, "sub alone")
		})
	}
}
