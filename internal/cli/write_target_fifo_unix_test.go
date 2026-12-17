//go:build unix && !aix && !solaris

package cli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/simon-lentz/yammm/diag"
)

// platformTargetCases returns the target kinds only a Unix host can create. The syscall package has no Mkfifo
// on aix, solaris or illumos.
func platformTargetCases() []writeTargetCase {
	return []writeTargetCase{{
		name: "a FIFO receives the bytes and stays a FIFO",
		setup: func(dir string) (string, error) {
			target := filepath.Join(dir, "pipe")
			return target, syscall.Mkfifo(target, 0o600)
		},
		check: func(_, target string, err error) string {
			if err != nil {
				return "writing into a FIFO failed: " + err.Error()
			}
			if info, statErr := os.Lstat(target); statErr != nil || info.Mode()&fs.ModeNamedPipe == 0 {
				return "the FIFO was replaced by a regular file"
			}
			return ""
		},
	}}
}

// A FIFO's open for writing waits for a reader.
func TestWriteFile_TheContextsEndStopsTheWaitForAReader(t *testing.T) {
	t.Parallel()
	fifo := filepath.Join(t.TempDir(), "out.md")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	// A reader ends an open left waiting.
	t.Cleanup(func() {
		if r, err := os.OpenFile(fifo, os.O_RDONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = r.Close()
		}
	})
	ctx := stopSoon(t)
	err := returnsWithin(t, 10*time.Second, func() error { return WriteFile(ctx, fifo, []byte("x")) })
	stop, ok := errors.AsType[*diag.ResultError](err)
	if !ok || !stop.Result.HasCode(diag.E_CONTEXT_CANCELLED) || !strings.Contains(err.Error(), "write "+fifo+": stopped") {
		t.Errorf("WriteFile = %v, want a cancellation naming the operand and the context's cause", err)
	}
}
