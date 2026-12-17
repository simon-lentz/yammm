//go:build unix && !aix && !solaris

package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/simon-lentz/yammm/diag"
)

// A FIFO's open for reading waits for a writer.
func TestReadFile_TheContextsEndStopsTheWaitForAWriter(t *testing.T) {
	t.Parallel()
	fifo := filepath.Join(t.TempDir(), "in.json")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	// A writer ends an open left waiting.
	t.Cleanup(func() {
		if w, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = w.Close()
		}
	})
	ctx := stopSoon(t)
	err := returnsWithin(t, 10*time.Second, func() error {
		_, err := ReadFile(ctx, fifo)
		return err
	})
	stop, ok := errors.AsType[*diag.ResultError](err)
	if !ok || !stop.Result.HasCode(diag.E_CONTEXT_CANCELLED) || !strings.Contains(err.Error(), "read "+fifo+": stopped") {
		t.Errorf("ReadFile = %v, want a cancellation naming the operand and the context's cause", err)
	}
}
