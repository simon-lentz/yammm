package hostpath

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// No tree on disk can show the bound, since the kernel answers ELOOP past its own of 32 or 40.
func TestRefusedWrite_FollowsTheLinkBoundAndRefusesTheNext(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "c")
	start := filepath.Join(dir, "l0") + string(filepath.Separator)
	require.ErrorIs(t, refusedWriteIn(chainLookups{dir: dir, n: maxLinkHops}, start), ErrNotDirectory)
	assert.ErrorIs(t, refusedWriteIn(chainLookups{dir: dir, n: maxLinkHops + 1}, start), errTooManyLinks)
}
