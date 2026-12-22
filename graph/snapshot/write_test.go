package snapshot_test

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/graph/snapshot"
)

// readOrMissing returns the content of path, or "<missing>".
func readOrMissing(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return "<missing>"
	}
	return string(b)
}

// assertNoStagingFiles fails when a file under dir ends in TmpSuffix. A missing dir holds none.
func assertNoStagingFiles(t *testing.T, dir string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		assert.False(t, !d.IsDir() && strings.HasSuffix(d.Name(), snapshot.TmpSuffix), "staging file left behind: %s", p)
		return nil
	})
	require.NoError(t, err)
}

func TestWriteFile_CreatesAndOverwrites(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "snap.ys")

	first := []byte("first-content")
	require.NoError(t, snapshot.WriteFile(path, first))
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, first, got)

	second := []byte("second-content-different-length")
	require.NoError(t, snapshot.WriteFile(path, second))
	got, err = os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, second, got, "the second write replaces the whole file")
	assertNoStagingFiles(t, dir)
}

func TestWriteFile_EmptyData(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "empty.ys")

	require.NoError(t, snapshot.WriteFile(path, []byte{}))

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Zero(t, info.Size())
	assertNoStagingFiles(t, dir)
}

func TestWriteFile_ModeMatchesOSCreate(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "snap.ys")
	require.NoError(t, snapshot.WriteFile(path, []byte("x")))
	ref, err := os.Create(filepath.Join(dir, "reference"))
	require.NoError(t, err)
	defer ref.Close()

	got, err := os.Stat(path)
	require.NoError(t, err)
	want, err := ref.Stat()
	require.NoError(t, err)
	assert.Equal(t, want.Mode().Perm(), got.Mode().Perm())
}

func TestWriteFile_CreateFailsOnNonexistentDirectory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "no-such-dir", "snap.ys")

	err := snapshot.WriteFile(path, []byte("payload"))
	require.ErrorIs(t, err, fs.ErrNotExist)
	assert.Contains(t, err.Error(), "create temp", "the error names the failing step")
	assertNoStagingFiles(t, dir)
}

// A sweep keyed on ".ys.tmp" recognizes a crashed write's staging file, and no two writers share one.
func TestWriteFile_AFailedRenameNamesItsStagingFileAndRemovesIt(t *testing.T) {
	t.Parallel()
	for _, base := range []string{"snap.ys", "a.b.ys", "noext"} {
		t.Run(base, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			path := filepath.Join(dir, base)
			// A non-empty directory at path makes the rename fail on every host.
			require.NoError(t, os.Mkdir(path, 0o750))
			require.NoError(t, os.WriteFile(filepath.Join(path, "sentinel"), []byte("x"), 0o600))
			ext := filepath.Ext(base)
			stem := strings.TrimSuffix(base, ext)

			var names []string
			for range 2 {
				err := snapshot.WriteFile(path, []byte("payload"))
				var link *os.LinkError
				require.ErrorAs(t, err, &link)
				assert.True(t, strings.HasPrefix(err.Error(), "rename temp to final: "), "the error names the failing step: %v", err)
				assert.Equal(t, dir, filepath.Dir(link.Old), "the staging file is beside the target")
				name := filepath.Base(link.Old)
				assert.True(t, strings.HasPrefix(name, stem+".") && strings.HasSuffix(name, ext+".tmp"),
					"staging name %q is not the stem, a token, the extension and .tmp", name)
				assert.NotEqual(t, base+snapshot.TmpSuffix, name, "the name every writer would share")
				names = append(names, name)
			}
			assert.NotEqual(t, names[0], names[1], "two writers got one staging file")
			assertNoStagingFiles(t, dir)
		})
	}
}

func TestWriteFile_ConcurrentDistinctPaths(t *testing.T) {
	dir := t.TempDir()

	letters := []byte{'A', 'B', 'C', 'D', 'E', 'F', 'G', 'H'}
	const n = 8
	var wg sync.WaitGroup
	writeErrs := make([]error, n)
	for i := range n {
		wg.Go(func() {
			path := filepath.Join(dir, fmt.Sprintf("snap-%d.ys", i))
			payload := bytes.Repeat([]byte{letters[i]}, 32)
			writeErrs[i] = snapshot.WriteFile(path, payload)
		})
	}
	wg.Wait()
	for i, err := range writeErrs {
		require.NoError(t, err, "goroutine %d write", i)
	}

	for i := range n {
		path := filepath.Join(dir, fmt.Sprintf("snap-%d.ys", i))
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		expected := bytes.Repeat([]byte{letters[i]}, 32)
		assert.Equal(t, expected, got, "goroutine %d's write should not be corrupted by a sibling", i)
	}
	assertNoStagingFiles(t, dir)
}

// The contenders differ in length, so a write that reaches the committed file after its rename shows as a
// mix.
func TestWriteFile_ConcurrentSamePath(t *testing.T) {
	letters := []byte("ABCDEFGH")
	contenders := make([][]byte, len(letters))
	for i, l := range letters {
		contenders[i] = bytes.Repeat([]byte{l}, 16<<i)
	}
	for round := range 200 {
		dir := t.TempDir()
		path := filepath.Join(dir, "racy.ys")
		errs := make([]error, len(contenders))
		var wg sync.WaitGroup
		for i := range contenders {
			wg.Go(func() { errs[i] = snapshot.WriteFile(path, contenders[i]) })
		}
		wg.Wait()

		var successes int
		for i, err := range errs {
			if err == nil {
				successes++
				continue
			}
			assert.Contains(t, err.Error(), "rename temp to final", "round %d: writer %d failed before its rename", round, i)
		}
		require.GreaterOrEqual(t, successes, 1, "round %d: no writer committed", round)

		got, err := os.ReadFile(path)
		require.NoError(t, err)
		require.True(t, slices.ContainsFunc(contenders, func(c []byte) bool { return bytes.Equal(got, c) }),
			"round %d: the committed file (%d bytes) matches no writer", round, len(got))
		assertNoStagingFiles(t, dir)
	}
}

// The test holds path+TmpSuffix open, as a concurrent writer could, and writes through it after WriteFile
// returns.
func TestWriteFile_HeldStagingFileLeavesTheCommitUnchanged(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "snap.ys")
	held, err := os.OpenFile(path+snapshot.TmpSuffix, os.O_RDWR|os.O_CREATE, 0o600)
	require.NoError(t, err)
	defer held.Close()

	data := []byte("committed-payload")
	require.NoError(t, snapshot.WriteFile(path, data))

	_, err = held.Write([]byte("sibling"))
	require.NoError(t, err)

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, data, got)
}

// The file can belong to a live writer.
func TestWriteFile_LeavesAnotherWritersStagingFileAlone(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "snap.ys")
	residue := path + snapshot.TmpSuffix
	require.NoError(t, os.WriteFile(residue, []byte("residue"), 0o600))

	fresh := []byte("fresh-content")
	require.NoError(t, snapshot.WriteFile(path, fresh))

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, fresh, got)

	kept, err := os.ReadFile(residue)
	require.NoError(t, err, "WriteFile removed a staging file it did not create")
	assert.Equal(t, []byte("residue"), kept)
}

func TestWriteFile_FollowsALinkAtThePath(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	links := map[string]string{
		"one.ys":      "real.ys",
		"two.ys":      "one.ys",
		"dangling.ys": "absent.ys",
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "real.ys"), []byte("old"), 0o600))
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	for _, c := range []struct{ link, reached string }{
		{"one.ys", "real.ys"},
		{"two.ys", "real.ys"},
		{"dangling.ys", "absent.ys"},
	} {
		payload := "through " + c.link
		require.NoError(t, snapshot.WriteFile(filepath.Join(dir, c.link), []byte(payload)), "WriteFile(%s)", c.link)
		assert.Equal(t, payload, readOrMissing(filepath.Join(dir, c.reached)), "WriteFile(%s): %s", c.link, c.reached)
	}
	for name, target := range links {
		got, err := os.Readlink(filepath.Join(dir, name))
		require.NoError(t, err, "%s is no longer a link", name)
		assert.Equal(t, target, got, "%s is no longer a link to %s", name, target)
	}
	assertNoStagingFiles(t, dir)
}

func TestWriteFile_EvaluatesADotDotOnThePathsText(t *testing.T) {
	t.Parallel()
	dir := linkedFixture(t)
	sep := string(filepath.Separator)
	require.NoError(t, snapshot.WriteFile(dir+sep+"link"+sep+".."+sep+"w.ys", []byte("text")))
	assert.Equal(t, "text", readOrMissing(filepath.Join(dir, "w.ys")), "the file beside the link")
	assert.Equal(t, "<missing>", readOrMissing(filepath.Join(dir, "real", "deep", "w.ys")), "the file the kernel reaches was written")
	assertNoStagingFiles(t, dir)
}

// On Unix the directory the link target's text names is sealed, so a staging file made there fails. Windows
// resolves the target on its text, so there the file the text names is the one written.
func TestWriteFile_StagesBesideTheFileALinkReaches(t *testing.T) {
	t.Parallel()
	dir := linkedFixture(t)
	sep := string(filepath.Separator)
	require.NoError(t, os.Symlink("link"+sep+".."+sep+"e.ys", filepath.Join(dir, "u.ys")))
	reached, other := filepath.Join(dir, "real", "deep", "e.ys"), filepath.Join(dir, "e.ys")
	if runtime.GOOS == "windows" {
		reached, other = other, reached
	} else {
		if os.Geteuid() == 0 {
			t.Skip("root ignores the write bit")
		}
		require.NoError(t, os.Chmod(dir, 0o550))       //nolint:gosec // a directory the test must not be able to write
		t.Cleanup(func() { _ = os.Chmod(dir, 0o750) }) //nolint:gosec // restoring the test's own directory
	}
	require.NoError(t, snapshot.WriteFile(filepath.Join(dir, "u.ys"), []byte("reached")), "WriteFile through u.ys")
	assert.Equal(t, "reached", readOrMissing(reached), "the file the link reaches, %s", reached)
	assert.Equal(t, "<missing>", readOrMissing(other), "%s, which the host does not reach", other)
	assertNoStagingFiles(t, dir)
}

func TestWriteFile_RefusesALinkCycle(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Symlink("b.ys", filepath.Join(dir, "a.ys")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	require.NoError(t, os.Symlink("a.ys", filepath.Join(dir, "b.ys")))
	err := snapshot.WriteFile(filepath.Join(dir, "a.ys"), []byte("x"))
	require.ErrorIs(t, err, syscall.ELOOP)
	assert.Contains(t, err.Error(), "resolve target", "the error names the failing step")
	for _, name := range []string{"a.ys", "b.ys"} {
		info, err := os.Lstat(filepath.Join(dir, name))
		require.NoError(t, err)
		assert.Equal(t, fs.ModeSymlink, info.Mode().Type(), "%s is no longer a link", name)
	}
	assertNoStagingFiles(t, dir)
}

// darwin and Linux set different bounds, so the bound is measured on the host.
func TestWriteFile_FollowsAsManyLinksAsTheKernel(t *testing.T) {
	t.Parallel()
	const chain = 300
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "end.ys"), []byte("old"), 0o600))
	prev := "end.ys"
	for i := 1; i <= chain; i++ {
		name := fmt.Sprintf("l%d.ys", i)
		if err := os.Symlink(prev, filepath.Join(dir, name)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		prev = name
	}
	bound := 0
	for bound < chain {
		if _, err := os.Stat(filepath.Join(dir, fmt.Sprintf("l%d.ys", bound+1))); err != nil {
			break
		}
		bound++
	}
	require.Less(t, bound, chain, "the kernel followed every link of the chain")
	require.NoError(t, snapshot.WriteFile(filepath.Join(dir, fmt.Sprintf("l%d.ys", bound)), []byte("new")), "a chain of %d links", bound)
	assert.Equal(t, "new", readOrMissing(filepath.Join(dir, "end.ys")), "the end of a chain of %d links", bound)
	err := snapshot.WriteFile(filepath.Join(dir, fmt.Sprintf("l%d.ys", bound+1)), []byte("x"))
	require.ErrorIs(t, err, syscall.ELOOP, "a chain of %d links, past the kernel's %d", bound+1, bound)
	assert.Equal(t, "new", readOrMissing(filepath.Join(dir, "end.ys")), "a refused chain wrote the end")
	assertNoStagingFiles(t, dir)
}

// The working directory is entered through a symbolic link, and ".." climbs to the link's own directory.
func TestWriteFile_ClimbsFromTheWorkingDirectoryAsSpelled(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "phys", "inner"), 0o750))
	require.NoError(t, os.Mkdir(filepath.Join(root, "logical"), 0o750))
	cwd := filepath.Join(root, "logical", "cwd")
	if err := os.Symlink(filepath.Join(root, "phys", "inner"), cwd); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	t.Chdir(cwd)
	require.NoError(t, snapshot.WriteFile(".."+string(filepath.Separator)+"x.ys", []byte("logical")))
	assert.Equal(t, "logical", readOrMissing(filepath.Join(root, "logical", "x.ys")), "the file the loader reads")
	assert.Equal(t, "<missing>", readOrMissing(filepath.Join(root, "phys", "x.ys")), "the file beside the directory the link reached was written")
}

// darwin counts a link's body and the rest of the path against MAXPATHLEN, so through a link of 1,014 bytes
// "/x.ys" fits and the longer staging name does not.
func TestWriteFile_ReplacesAFileReachedThroughALongLink(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the link needs a Unix kernel's MAXPATHLEN arithmetic")
	}
	dir := t.TempDir()
	link := filepath.Join(dir, "L")
	require.NoError(t, os.Symlink(strings.Repeat("./", 507), link))
	path := filepath.Join(link, "x.ys")
	require.NoError(t, os.WriteFile(path, []byte("old"), 0o600), "the target itself must be writable")
	require.NoError(t, snapshot.WriteFile(path, []byte("new")), "WriteFile through a 1,014-byte link")
	got, err := os.ReadFile(filepath.Join(dir, "x.ys"))
	require.NoError(t, err)
	assert.Equal(t, "new", string(got), "the file the link reaches")
	entries, _ := os.ReadDir(dir)
	assert.Len(t, entries, 2, "the directory holds the link and the file alone")
}

// The kernel reads the target from the link's directory, so only the target counts against the path limit.
func TestWriteFile_ReplacesTheFileALongFinalLinkNames(t *testing.T) {
	t.Parallel()
	limit := map[string]int{"darwin": 1024, "linux": 4096}[runtime.GOOS]
	if limit == 0 {
		t.Skipf("the path limit of %s is not known here", runtime.GOOS)
	}
	dir := t.TempDir()
	target := strings.Repeat("./", (limit-len("x.ys")-16)/2) + "x.ys"
	link := filepath.Join(dir, "L.ys")
	require.NoError(t, os.Symlink(target, link))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "x.ys"), []byte("old"), 0o600))
	got, err := os.ReadFile(link)
	require.NoError(t, err, "the kernel does not read the file through the link")
	require.Equal(t, "old", string(got), "the kernel does not read the file through the link")
	_, err = os.Lstat(dir + string(filepath.Separator) + target)
	require.ErrorIs(t, err, syscall.ENAMETOOLONG, "the joined target")
	require.NoError(t, snapshot.WriteFile(link, []byte("new")), "WriteFile through a %d-byte link target", len(target))
	assert.Equal(t, "new", readOrMissing(filepath.Join(dir, "x.ys")), "the file the link names")
	info, err := os.Lstat(link)
	require.NoError(t, err)
	assert.Equal(t, fs.ModeSymlink, info.Mode().Type(), "the link is no longer a link")
	assertNoStagingFiles(t, dir)
}

func TestWriteFile_ACycleInADirectoryIsRefusedBeforeStaging(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink("d2", filepath.Join(dir, "d1")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	require.NoError(t, os.Symlink("d1", filepath.Join(dir, "d2")))
	deep := filepath.Join(dir, "to-deep")
	require.NoError(t, os.Symlink(filepath.Join("d1", "sub", "snap.ys"), deep))
	require.NoError(t, os.Symlink(filepath.Join("d1", "y"), filepath.Join(dir, "mid")))
	sep := string(filepath.Separator)
	for name, p := range map[string]string{
		"file in the cycle":           filepath.Join(dir, "d1", "snap.ys"),
		"file below the cycle":        filepath.Join(dir, "d1", "sub", "snap.ys"),
		"link into the cycle":         deep,
		"file below a link into it":   filepath.Join(dir, "mid", "snap.ys"),
		"the cycle in directory form": filepath.Join(dir, "d1") + sep,
		"below the cycle in dir form": filepath.Join(dir, "d1", "sub") + sep,
	} {
		t.Run(name, func(t *testing.T) {
			err := snapshot.WriteFile(p, []byte("x"))
			require.ErrorIs(t, err, syscall.ELOOP, "WriteFile(%s)", p)
			assert.True(t, strings.HasPrefix(err.Error(), "resolve target: "), "WriteFile(%s): %v, want the refusal before staging", p, err)
		})
	}
	assertNoStagingFiles(t, dir)
}

func TestWriteFile_ALongLinkIntoABadDirectoryNamesItsCause(t *testing.T) {
	t.Parallel()
	limit := map[string]int{"darwin": 1024, "linux": 4096}[runtime.GOOS]
	if limit == 0 {
		t.Skipf("the path limit of %s is not known here", runtime.GOOS)
	}
	for name, c := range map[string]struct {
		base string
		want error
	}{
		"missing directory": {"missing/x.ys", syscall.ENOENT},
		"file as directory": {"file.txt/x.ys", syscall.ENOTDIR},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			base, want := c.base, c.want
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "file.txt"), nil, 0o600))
			link := filepath.Join(dir, "L.ys")
			require.NoError(t, os.Symlink(strings.Repeat("./", (limit-len(base)-16)/2)+base, link))
			require.ErrorIs(t, snapshot.WriteFile(link, []byte("new")), want)
			assertNoStagingFiles(t, dir)
		})
	}
}

func TestWriteFile_HoldsNoDescriptor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no descriptor table to count")
	}
	dir := t.TempDir()
	for name, target := range map[string]string{"a.ys": "b.ys", "b.ys": "x.ys"} {
		require.NoError(t, os.Symlink(target, filepath.Join(dir, name)))
	}
	paths := []string{"a.ys"}
	if os.Symlink("", filepath.Join(dir, "e.ys")) == nil {
		paths = append(paths, "e.ys")
	}
	count := func() int {
		entries, err := os.ReadDir("/dev/fd")
		if err != nil {
			t.Skipf("/dev/fd cannot be read: %v", err)
		}
		return len(entries)
	}
	before := count()
	for range 32 {
		for _, p := range paths {
			_ = snapshot.WriteFile(filepath.Join(dir, p), []byte("x"))
		}
	}
	assert.LessOrEqual(t, count(), before+4, "open descriptors before the writes: %d", before)
}

// The directory fits the limit, and the path does not.
func TestWriteFile_AnOperandPastThePathLimitIsRefused(t *testing.T) {
	t.Parallel()
	limit := map[string]int{"darwin": 1024, "linux": 4096}[runtime.GOOS]
	if limit == 0 {
		t.Skipf("the path limit of %s is not known here", runtime.GOOS)
	}
	dir := t.TempDir()
	for len(dir) < limit-200 {
		dir = filepath.Join(dir, strings.Repeat("a", 100))
	}
	require.NoError(t, os.MkdirAll(dir, 0o700))
	p := filepath.Join(dir, strings.Repeat("n", 240)+".ys")
	err := snapshot.WriteFile(p, []byte("x"))
	require.ErrorIs(t, err, syscall.ENAMETOOLONG, "WriteFile of a %d-byte path", len(p))
	assert.True(t, strings.HasPrefix(err.Error(), "resolve target: "), "%v, want the refusal before staging", err)
	entries, _ := os.ReadDir(dir)
	assert.Empty(t, entries, "WriteFile left an entry in its directory")
}

func TestWriteFile_ATrailingSeparatorNamesADirectory(t *testing.T) {
	t.Parallel()
	for name, suffix := range map[string]string{"separator": string(filepath.Separator), "separator and dot": string(filepath.Separator) + "."} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			existing := filepath.Join(dir, "old.ys")
			require.NoError(t, os.WriteFile(existing, []byte("old"), 0o600))
			require.Error(t, snapshot.WriteFile(existing+suffix, []byte("new")), "WriteFile(%q) wrote over a regular file", existing+suffix)
			got, _ := os.ReadFile(existing)
			assert.Equal(t, "old", string(got), "WriteFile(%q) changed old.ys", existing+suffix)

			absent := filepath.Join(dir, "new.ys")
			require.Error(t, snapshot.WriteFile(absent+suffix, []byte("new")), "WriteFile(%q) wrote a regular file", absent+suffix)
			_, err := os.Lstat(absent)
			require.ErrorIs(t, err, fs.ErrNotExist, "WriteFile(%q) left a file at new.ys", absent+suffix)
			entries, _ := os.ReadDir(dir)
			assert.Len(t, entries, 1, "the directory holds old.ys alone")
		})
	}
}

// An existing directory in directory form is refused by the staging step's EISDIR, before a staging file is
// made beside it.
func TestWriteFile_ADirectoryFormIsRefusedBeforeStaging(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "old.ys")
	require.NoError(t, os.WriteFile(existing, []byte("old"), 0o600))
	sep := string(filepath.Separator)

	for name, typed := range map[string]string{
		"a file with a separator":         existing + sep,
		"a file with a separator and dot": existing + sep + ".",
		"an absent file":                  filepath.Join(dir, "new.ys") + sep,
		"below a file":                    filepath.Join(existing, "x.ys") + sep,
		"through an absent directory":     filepath.Join(dir, "x") + sep + ".." + sep + "old.ys" + sep,
	} {
		t.Run(name, func(t *testing.T) {
			err := snapshot.WriteFile(typed, []byte("new"))
			var pe *fs.PathError
			require.ErrorAs(t, err, &pe)
			assert.Equal(t, typed, pe.Path, "the error names the typed path")
			assert.Equal(t, "stat", pe.Op)
			require.ErrorIs(t, err, syscall.ENOTDIR)
			require.NotErrorIs(t, err, fs.ErrNotExist)
			assert.True(t, strings.HasPrefix(err.Error(), "resolve target: "), "%v, want the refusal before staging", err)
		})
	}

	underMissing := filepath.Join(dir, "nodir", "new.ys") + sep
	err := snapshot.WriteFile(underMissing, []byte("new"))
	var pe *fs.PathError
	require.ErrorAs(t, err, &pe)
	assert.Equal(t, underMissing, pe.Path, "the missing directory's error names the path")
	require.ErrorIs(t, err, fs.ErrNotExist)
	var nested *fs.PathError
	assert.NotErrorAs(t, pe.Err, &nested, "one path error, naming the path once: %v", err)
	assert.True(t, strings.HasPrefix(err.Error(), "resolve target: "), "%v, want the refusal before staging", err)

	sub := filepath.Join(dir, "sub")
	require.NoError(t, os.Mkdir(sub, 0o700))
	for _, typed := range []string{sub, sub + sep} {
		require.Error(t, snapshot.WriteFile(typed, []byte("new")), "WriteFile(%q) wrote over a directory", typed)
		info, err := os.Stat(sub)
		require.NoError(t, err)
		assert.True(t, info.IsDir(), "WriteFile(%q) replaced the directory", typed)
	}
	err = snapshot.WriteFile(sub+sep, []byte("new"))
	require.ErrorIs(t, err, syscall.EISDIR)
	assert.True(t, strings.HasPrefix(err.Error(), "create temp: stage "), "%v, want EISDIR from the staging step, before a staging file is made", err)
	entries, _ := os.ReadDir(dir)
	assert.Len(t, entries, 2, "the directory holds old.ys and sub alone")
}

// A link typed in directory form is judged at the typed path before any link is followed, since Win32 drops a
// trailing "\." and reads the link itself.
func TestWriteFile_ALinkTargetInDirectoryFormIsRefused(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "old.ys")
	require.NoError(t, os.WriteFile(existing, []byte("old"), 0o600))
	sep := string(filepath.Separator)
	for link, target := range map[string]string{"to-old": "old.ys" + sep, "to-new": "new.ys" + sep, "plain": "old.ys"} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	for _, link := range []string{"to-old", "to-new"} {
		t.Run(link, func(t *testing.T) {
			err := snapshot.WriteFile(filepath.Join(dir, link), []byte("new"))
			require.ErrorIs(t, err, syscall.ENOTDIR)
			require.NotErrorIs(t, err, fs.ErrNotExist)
			var pe *fs.PathError
			require.ErrorAs(t, err, &pe)
			assert.Equal(t, "stat", pe.Op)
			assert.True(t, strings.HasSuffix(pe.Path, sep), "the error names the target in directory form: %v", err)
			assert.True(t, strings.HasPrefix(err.Error(), "resolve target: "), "%v, want the refusal before staging", err)
		})
	}
	typed := filepath.Join(dir, "plain") + sep + "."
	err := snapshot.WriteFile(typed, []byte("new"))
	var pe *fs.PathError
	require.ErrorAs(t, err, &pe)
	assert.Equal(t, "stat", pe.Op)
	assert.Equal(t, typed, pe.Path)
	require.ErrorIs(t, err, syscall.ENOTDIR)
	got, err := os.ReadFile(existing)
	require.NoError(t, err)
	assert.Equal(t, "old", string(got), "old.ys changed")

	loop := filepath.Join(dir, "loop")
	require.NoError(t, os.Symlink("loop", loop))
	err = snapshot.WriteFile(loop+sep, []byte("new"))
	require.Error(t, err)
	assert.True(t, strings.HasPrefix(err.Error(), "resolve target: "), "%v, want the loop refused before staging", err)
	entries, _ := os.ReadDir(dir)
	assert.Len(t, entries, 5, "the directory holds old.ys and the four links alone")
}

func TestWriteFile_ALinkToADirectoryInDirectoryFormIsRefused(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "d"), 0o750))
	link := filepath.Join(dir, "link")
	if err := os.Symlink("d", link); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	require.NoError(t, os.Symlink("link"+string(filepath.Separator), filepath.Join(dir, "via")))
	for name, p := range map[string]string{"the link in directory form": link + string(filepath.Separator), "a link to it": filepath.Join(dir, "via")} {
		t.Run(name, func(t *testing.T) {
			require.ErrorIs(t, snapshot.WriteFile(p, []byte("new")), syscall.EISDIR)
			info, err := os.Lstat(link)
			require.NoError(t, err)
			assert.Equal(t, fs.ModeSymlink, info.Mode().Type(), "the link is no longer a link")
		})
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "d"))
	assert.Empty(t, entries, "the directory gained an entry")
	entries, _ = os.ReadDir(dir)
	assert.Len(t, entries, 3, "the parent holds d, link and via alone")
}
