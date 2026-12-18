package snapshot_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// linkedFixture builds dir/link -> real/deep/x and returns dir, so link/../f names dir/f on the text and
// dir/real/deep/f on disk.
func linkedFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "real", "deep", "x"), 0o750))
	if err := os.Symlink(filepath.Join("real", "deep", "x"), filepath.Join(dir, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	return dir
}
