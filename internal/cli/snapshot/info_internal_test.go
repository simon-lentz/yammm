package snapshot

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// No entry read before the cancellation stands beside the fatal issue.
func TestScanDir_ACancellationAtAnyCheckReturnsItsCauseAlone(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, name := range []string{"a.ys", "b.ys", "c.ys"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0o600))
	}
	checks := yammmtest.CountChecks(t.Context(), func(ctx context.Context) {
		entries, res := scanDir(ctx, dir)
		assert.Len(t, entries, 3)
		assert.NoError(t, diagnostictest.Err(res))
	})
	require.Greater(t, checks, int64(2), "no check comes after the scan read a file")

	yammmtest.AssertCancelledCallsUnwrap(t, func(ctx context.Context) error {
		entries, res := scanDir(ctx, dir)
		if res.HasFatal() {
			assert.Empty(t, entries)
			assert.True(t, res.HasCode(diagnostic.E_CONTEXT_CANCELLED))
			assert.False(t, res.HasCode(snapshot.E_SNAPSHOT_IO))
		}
		return diagnostictest.Err(res)
	})
}
