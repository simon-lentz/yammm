package yammmtest

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mustDiskSpelling(t *testing.T, p string) string {
	t.Helper()
	spelled, err := DiskSpelling(p)
	require.NoError(t, err, p)
	return spelled
}

func mustWriteFile(t *testing.T, p string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o750))
	require.NoError(t, os.WriteFile(p, nil, 0o600))
}

func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

func TestDiskSpelling_EveryComponentIsAListedNameThatIsNotALink(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "Sub")
	require.NoError(t, os.Mkdir(dir, 0o750))

	got := mustDiskSpelling(t, dir)
	require.True(t, filepath.IsAbs(got), "DiskSpelling(%q) = %q, which is not absolute", dir, got)
	for p := got; filepath.Dir(p) != p; p = filepath.Dir(p) {
		info, err := os.Lstat(p)
		require.NoError(t, err, p)
		assert.Zero(t, info.Mode()&fs.ModeSymlink, "%q, a prefix of %q, is a symbolic link", p, got)
		entries, err := os.ReadDir(filepath.Dir(p))
		require.NoError(t, err, filepath.Dir(p))
		assert.True(t, slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() == filepath.Base(p) }), "%q lists no entry named %q, a component of %q", filepath.Dir(p), filepath.Base(p), got)
	}
}

func TestDiskSpelling_WritesANameAsItsDirectoryListsIt(t *testing.T) {
	t.Parallel()

	t.Run("a name typed in another case", func(t *testing.T) {
		t.Parallel()
		base := t.TempDir()
		if !CaseFoldingFilesystem(t, base) {
			t.Skip("the filesystem is case-sensitive, so two spellings name two files")
		}
		mustWriteFile(t, filepath.Join(base, "Proj", "File.yammm"))

		typed := filepath.Join(base, "proj", "file.yammm")
		want := filepath.Join(mustDiskSpelling(t, base), "Proj", "File.yammm")
		assert.Equal(t, want, mustDiskSpelling(t, typed), typed)
	})

	t.Run("a composed name for a decomposed entry", func(t *testing.T) {
		t.Parallel()
		base := t.TempDir()
		mustWriteFile(t, filepath.Join(base, "cafe\u0301.yammm"))
		typed := filepath.Join(base, "caf\u00e9.yammm")
		if _, err := os.Stat(typed); err != nil {
			t.Skip("the filesystem tells the two normalization forms apart")
		}

		want := filepath.Join(mustDiskSpelling(t, base), "cafe\u0301.yammm")
		assert.Equal(t, want, mustDiskSpelling(t, typed), typed)
	})
}

func TestDiskSpelling_PrefersTheExactNameWhereTwoNamesDifferOnlyInCase(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	if CaseFoldingFilesystem(t, base) {
		t.Skip("the filesystem folds case, so it cannot list File and file side by side")
	}
	mustWriteFile(t, filepath.Join(base, "File"))
	mustWriteFile(t, filepath.Join(base, "file"))

	typed := filepath.Join(base, "file")
	want := filepath.Join(mustDiskSpelling(t, base), "file")
	assert.Equal(t, want, mustDiskSpelling(t, typed), typed)
}

// The link sorts before the file in the listing, so a walk that reached the same-file match first would
// return the link's name.
func TestDiskSpelling_PrefersANameMatchOverAnotherLinkToTheSameFile(t *testing.T) {
	t.Parallel()

	rows := []struct {
		name         string
		listed       string
		typed        string
		foldedReason string
	}{
		{
			name:   "a name typed in another case",
			listed: "File.yammm", typed: "file.yammm",
			foldedReason: "the filesystem is case-sensitive, so two spellings name two files",
		},
		{
			name:   "a decomposed name for a composed entry",
			listed: "café.yammm", typed: "café.yammm",
			foldedReason: "the filesystem tells the two normalization forms apart",
		},
	}

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			base := t.TempDir()
			mustWriteFile(t, filepath.Join(base, row.listed))
			typed := filepath.Join(base, row.typed)
			if _, err := os.Stat(typed); err != nil {
				t.Skip(row.foldedReason)
			}
			if err := os.Link(filepath.Join(base, row.listed), filepath.Join(base, "A.yammm")); err != nil {
				t.Skipf("hard links unavailable: %v", err)
			}

			want := filepath.Join(mustDiskSpelling(t, base), row.listed)
			assert.Equal(t, want, mustDiskSpelling(t, typed), typed)
		})
	}
}

// The filesystem finds a name that neither strings.EqualFold nor NFC equates with its listed name.
func TestDiskSpelling_FindsAnEntryListedUnderANameNoFoldingMatches(t *testing.T) {
	t.Parallel()

	t.Run("a name the filesystem folds with full case folding", func(t *testing.T) {
		t.Parallel()
		base := t.TempDir()
		mustWriteFile(t, filepath.Join(base, "straße.yammm"))
		// Full case folding maps ß to ss; the simple folding strings.EqualFold
		// applies does not.
		typed := filepath.Join(base, "STRASSE.yammm")
		if _, err := os.Stat(typed); err != nil {
			t.Skip("the filesystem does not find straße.yammm as STRASSE.yammm")
		}

		want := filepath.Join(mustDiskSpelling(t, base), "straße.yammm")
		assert.Equal(t, want, mustDiskSpelling(t, typed), typed)
	})

	t.Run("a Windows 8.3 short name", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS != "windows" {
			t.Skip("only Windows lists an entry under an 8.3 short name")
		}
		base := t.TempDir()
		long := filepath.Join(base, "Long Directory Name")
		mustWriteFile(t, filepath.Join(long, "f.yammm"))
		short := shortPathName(t, long)
		if filepath.Base(short) == filepath.Base(long) {
			t.Skipf("the volume holding %q does not generate 8.3 short names", base)
		}

		typed := filepath.Join(short, "f.yammm")
		want := filepath.Join(mustDiskSpelling(t, base), "Long Directory Name", "f.yammm")
		assert.Equal(t, want, mustDiskSpelling(t, typed), typed)
	})
}

// A ".." in a target is taken on Unix from the directory the target reaches, and on Windows from the target's
// text.
func TestDiskSpelling_ResolvesSymbolicLinks(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	spelledBase := mustDiskSpelling(t, base)
	mustWriteFile(t, filepath.Join(base, "real", "f.yammm"))
	require.NoError(t, os.MkdirAll(filepath.Join(base, "a", "b"), 0o750))
	sep := string(filepath.Separator)
	// b's parent on disk is a; the textual parent of "b-link/.." is base.
	upWant := "a"
	if runtime.GOOS == "windows" {
		upWant = "."
	}

	rows := []struct {
		name         string
		link, target string
		in, want     string
	}{
		{
			name: "a relative target",
			link: "rel", target: "real",
			in: filepath.Join("rel", "f.yammm"), want: filepath.Join("real", "f.yammm"),
		},
		{
			name: "an absolute target",
			link: "abs", target: filepath.Join(base, "real"),
			in: filepath.Join("abs", "f.yammm"), want: filepath.Join("real", "f.yammm"),
		},
		{
			name: "a target whose .. follows a link",
			link: "up", target: "b-link" + sep + "..",
			in: "up", want: upWant,
		},
	}

	symlinkOrSkip(t, filepath.Join("a", "b"), filepath.Join(base, "b-link"))
	for _, row := range rows {
		symlinkOrSkip(t, row.target, filepath.Join(base, row.link))
	}

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			in := filepath.Join(base, row.in)
			assert.Equal(t, filepath.Join(spelledBase, row.want), mustDiskSpelling(t, in), in)
		})
	}

	t.Run("a cycle of links is an error", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		symlinkOrSkip(t, "loop-b", filepath.Join(dir, "loop-a"))
		symlinkOrSkip(t, "loop-a", filepath.Join(dir, "loop-b"))
		_, err := DiskSpelling(filepath.Join(dir, "loop-a"))
		assert.ErrorIs(t, err, errTooManyLinks)
	})
}

func TestDiskSpelling_RefusesAPathThatDoesNotExist(t *testing.T) {
	t.Parallel()

	missing := filepath.Join(t.TempDir(), "missing", "f.yammm")
	_, err := DiskSpelling(missing)
	assert.ErrorIs(t, err, fs.ErrNotExist, missing)
}

func TestCaseFoldingFilesystem_AgreesWithTheFilesystemAndRemovesItsProbe(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	var folds bool
	// Registered after t.TempDir, so it runs once the subtest's cleanup has
	// removed the probe and before the directory itself is removed.
	t.Cleanup(func() {
		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		assert.Empty(t, entries, dir)

		mustWriteFile(t, filepath.Join(dir, "FoldCheck"))
		_, statErr := os.Stat(filepath.Join(dir, "foldcheck"))
		assert.Equal(t, statErr == nil, folds, "whether FoldCheck is found as foldcheck")
	})
	t.Run("probe", func(t *testing.T) {
		t.Parallel()
		folds = CaseFoldingFilesystem(t, dir)
	})
}
