package snapshot_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/snapshot"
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

// collectScanDir drains the iterator into its entries and the error that stopped it. It asserts the zero
// entry beside that error, and reads on to assert that the scan yields nothing after it.
func collectScanDir(t *testing.T, ctx context.Context, dir string) (entries []snapshot.ScanEntry, stop error) {
	t.Helper()
	for entry, err := range snapshot.ScanDir(ctx, dir) {
		switch {
		case stop != nil:
			assert.Fail(t, "the scan yielded after it stopped", "%+v beside %v, after %v", entry, err, stop)
		case err != nil:
			assert.Equal(t, snapshot.ScanEntry{}, entry, "the entry beside %v", err)
			stop = err
		default:
			entries = append(entries, entry)
		}
	}
	return entries, stop
}
