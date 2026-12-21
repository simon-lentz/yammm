package hostpath_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/hostpath"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// darwin's stat follows links with no bound on the path they reach, and realpath(3) cannot write an answer of
// PATH_MAX bytes or more.
func TestResolve_RefusesAPathWhoseResolvedFormExceedsPathMax(t *testing.T) {
	t.Parallel()
	if typed, ok := os.LookupEnv(childResolveEnv); ok {
		got, err := hostpath.Resolve(typed)
		require.ErrorIs(t, err, syscall.ENAMETOOLONG, "Resolve = %q", got)
		return
	}

	// base/hop/hop resolves to base/chain/chain, past PATH_MAX, while each link's target is under it. darwin
	// refuses mkdir by a path that resolves that far, so the tree is built through a directory descriptor.
	base := yammmtest.Must(yammmtest.DiskSpelling(t.TempDir()))
	chain := filepath.Join(slices.Repeat([]string{strings.Repeat("d", 200)}, 4)...)
	root, err := os.OpenRoot(base)
	require.NoError(t, err)
	defer root.Close()
	require.NoError(t, root.MkdirAll(filepath.Join(chain, chain), 0o750))
	for _, link := range []string{"hop", filepath.Join(chain, "hop")} {
		require.NoError(t, root.Symlink(chain, link))
	}
	typed := filepath.Join(base, "hop", "hop")
	require.GreaterOrEqual(t, len(filepath.Join(base, chain, chain)), 1024, "the resolved path reaches PATH_MAX")
	info, err := os.Stat(typed)
	require.NoError(t, err)
	require.True(t, info.IsDir(), "the links reach a directory")
	resolveInChild(t, "TestResolve_RefusesAPathWhoseResolvedFormExceedsPathMax", typed, "")
}

// The directory's real path is past PATH_MAX, which the kernel enters and the speller cannot write.
func TestResolve_RefusesALinkTargetWhoseDotDotHasNoSpelling(t *testing.T) {
	t.Parallel()
	if typed, ok := os.LookupEnv(childResolveEnv); ok {
		got, err := hostpath.Resolve(typed)
		require.ErrorIs(t, err, syscall.ENAMETOOLONG, "Resolve = %q", got)
		require.NotErrorIs(t, err, hostpath.ErrNotDirectory)
		assert.Equal(t, 1, strings.Count(err.Error(), typed), "the error names the path once: %v", err)
		// A refusal at a later hop names the link it was reading.
		if link := os.Getenv(childWantEnv); link != "" {
			assert.Contains(t, err.Error(), strconv.Quote(link))
		}
		return
	}

	// lnk's target is under PATH_MAX and its directory's real path past it. darwin refuses mkdir by a path
	// that resolves that far, so a directory descriptor builds the tree.
	base := yammmtest.Must(yammmtest.DiskSpelling(t.TempDir()))
	chain := filepath.Join(slices.Repeat([]string{strings.Repeat("d", 200)}, 4)...)
	last := 1046 - len(base) - len(string(filepath.Separator)+chain+string(filepath.Separator))
	if last < 1 || last > 255 {
		t.Skipf("the temporary directory %q leaves no element length for a real path of 1,046 bytes", base)
	}
	target := filepath.Join(chain, strings.Repeat("e", last))
	root, err := os.OpenRoot(base)
	require.NoError(t, err)
	defer root.Close()
	require.NoError(t, root.MkdirAll(target, 0o750))
	require.NoError(t, root.Symlink(target, "lnk"))
	require.NoError(t, root.Symlink("lnk/../m.yammm", "dl"))
	require.NoError(t, root.Symlink("nothing", filepath.Join(target, "inner")))
	typed := filepath.Join(base, "dl")
	_, err = os.Stat(typed)
	require.ErrorIs(t, err, fs.ErrNotExist, "the kernel's answer for the file the link climbs to")
	resolveInChild(t, "TestResolve_RefusesALinkTargetWhoseDotDotHasNoSpelling", typed, "")
	resolveInChild(t, "TestResolve_RefusesALinkTargetWhoseDotDotHasNoSpelling", filepath.Join(base, "lnk", "inner"), "")
	require.NoError(t, root.Symlink("dl", "via"))
	resolveInChild(t, "TestResolve_RefusesALinkTargetWhoseDotDotHasNoSpelling", filepath.Join(base, "via"), typed)
	require.NoError(t, root.WriteFile(filepath.Join(filepath.Dir(target), "m.yammm"), nil, 0o600))
	_, err = os.Stat(typed)
	require.NoError(t, err, "the file the link climbs to")
	resolveInChild(t, "TestResolve_RefusesALinkTargetWhoseDotDotHasNoSpelling", typed, "")
}
