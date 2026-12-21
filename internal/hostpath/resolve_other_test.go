//go:build !darwin && !windows

package hostpath_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/hostpath"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// filepath.EvalSymlinks refuses a resolved form longer than PATH_MAX, which stat reaches through links.
func TestResolve_NamesAPathPastPathMaxOnce(t *testing.T) {
	t.Parallel()
	// base/hop/hop resolves to base/chain/chain, past Linux's PATH_MAX of 4096, while each link's target is
	// under it.
	base := yammmtest.Must(yammmtest.DiskSpelling(t.TempDir()))
	chain := filepath.Join(slices.Repeat([]string{strings.Repeat("d", 200)}, 11)...)
	root, err := os.OpenRoot(base)
	require.NoError(t, err)
	t.Cleanup(func() { _ = root.Close() })
	require.NoError(t, root.MkdirAll(filepath.Join(chain, chain), 0o750))
	for link, target := range map[string]string{
		"hop":                                chain,
		filepath.Join(chain, "hop"):          chain,
		filepath.Join(chain, chain, "inner"): "nothing",
		"dl":                                 "hop/hop/../m.yammm",
	} {
		require.NoError(t, root.Symlink(target, link))
	}
	hop := filepath.Join(base, "hop", "hop")
	info, err := os.Stat(hop)
	require.NoError(t, err)
	require.True(t, info.IsDir(), "the links reach a directory")

	tooLong := syscall.ENAMETOOLONG.Error()
	for typed, want := range map[string]string{
		hop:                         "resolve " + hop + ": " + tooLong,
		filepath.Join(hop, "inner"): "resolve " + filepath.Join(hop, "inner") + ": spell the link's directory: evalsymlinks " + hop + ": " + tooLong,
		filepath.Join(base, "dl"):   "resolve " + filepath.Join(base, "dl") + `: link target "hop/hop/../m.yammm": evalsymlinks ` + hop + "/..: " + tooLong,
	} {
		t.Run(strings.TrimPrefix(typed, base), func(t *testing.T) {
			t.Parallel()
			_, err := hostpath.Resolve(typed)
			require.ErrorIs(t, err, syscall.ENAMETOOLONG)
			assert.EqualError(t, err, want)
		})
	}
}
