//go:build darwin || linux

package snapshot_test

import (
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/graph/snapshot"
)

const failedWriteDirEnv = "YAMMM_SNAPSHOT_FAILED_WRITE_DIR"

// The process's file size limit fails the write. It is set in a child process, so it never cuts this test's
// own output.
func TestWriteFile_AFailedWriteLeavesNoStagingFile(t *testing.T) {
	if dir, ok := os.LookupEnv(failedWriteDirEnv); ok {
		signal.Ignore(syscall.SIGXFSZ)
		var old syscall.Rlimit
		require.NoError(t, syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old))
		// The hard limit stays, so the child can restore the soft one and write its coverage data at exit.
		require.NoError(t, syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 4, Max: old.Max}))
		err := snapshot.WriteFile(filepath.Join(dir, "s.ys"), []byte("0123456789"))
		require.NoError(t, syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old))
		require.Error(t, err, "a write past the file size limit reported success")
		return
	}
	t.Parallel()
	dir := t.TempDir()
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestWriteFile_AFailedWriteLeavesNoStagingFile$", "-test.count=1") //nolint:gosec // runs this test binary again
	child.Env = append(os.Environ(), failedWriteDirEnv+"="+dir)
	out, err := child.CombinedOutput()
	require.NoError(t, err, "the child write failed:\n%s", out)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, entries, "a failed write left a file")
}
