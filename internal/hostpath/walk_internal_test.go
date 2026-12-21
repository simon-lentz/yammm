package hostpath

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The link passes the kernel's check and is rewritten into a cycle before the walk follows it.
func TestLinkWalk_RefusesAChainRewrittenPastItsBound(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	link, other := filepath.Join(dir, "L"), filepath.Join(dir, "M")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "f"), nil, 0o600))
	if err := os.Symlink("f", link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	w, err := WalkLinks(link)
	require.NoError(t, err)
	defer w.Close()
	require.NoError(t, os.Remove(link))
	require.NoError(t, os.Symlink("M", link))
	require.NoError(t, os.Symlink("L", other))
	for range 4 * maxLinkHops {
		if err = w.Follow(); err != nil {
			break
		}
	}
	require.ErrorIs(t, err, syscall.ELOOP)
	assert.Len(t, w.Names(), maxLinkHops+1, "the walk followed its bound of links")
}
