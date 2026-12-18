//go:build darwin || linux

package snapshot_test

import (
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/simon-lentz/yammm/snapshot"
)

const failedWriteDirEnv = "YAMMM_SNAPSHOT_FAILED_WRITE_DIR"

// The process's file size limit fails the write. It is set in a child process, so it never cuts this test's
// own output.
func TestWriteFile_AFailedWriteLeavesNoStagingFile(t *testing.T) {
	if dir, ok := os.LookupEnv(failedWriteDirEnv); ok {
		signal.Ignore(syscall.SIGXFSZ)
		var old syscall.Rlimit
		if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
			t.Fatal(err)
		}
		// The hard limit stays, so the child can restore the soft one and write its coverage data at exit.
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 4, Max: old.Max}); err != nil {
			t.Fatal(err)
		}
		err := snapshot.WriteFile(filepath.Join(dir, "s.ys"), []byte("0123456789"))
		if rerr := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old); rerr != nil {
			t.Fatal(rerr)
		}
		if err == nil {
			t.Fatal("a write past the file size limit reported success")
		}
		return
	}
	t.Parallel()
	dir := t.TempDir()
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestWriteFile_AFailedWriteLeavesNoStagingFile$", "-test.count=1") //nolint:gosec // runs this test binary again
	child.Env = append(os.Environ(), failedWriteDirEnv+"="+dir)
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("the child write failed: %v\n%s", err, out)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		t.Errorf("a failed write left %s", e.Name())
	}
}
