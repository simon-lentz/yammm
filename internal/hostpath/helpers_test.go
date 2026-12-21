package hostpath_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// symlink makes link a symbolic link to target, and skips t on a host that makes none.
func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

// openFile opens p for reading and closes it when t ends, after its subtests.
func openFile(t *testing.T, p string) *os.File {
	t.Helper()
	f, err := os.Open(p)
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.Close() })
	return f
}
