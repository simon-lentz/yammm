//go:build unix && !aix && !solaris

package cli_test

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/cli"
)

// A FIFO's open for reading waits for a writer.
func TestReadFile_TheContextsEndStopsTheWaitForAWriter(t *testing.T) {
	t.Parallel()
	fifo := filepath.Join(t.TempDir(), "in.json")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	// A writer ends an open left waiting.
	t.Cleanup(func() {
		if w, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = w.Close()
		}
	})
	ctx := stopSoon(t)
	err := returnsWithin(t, 10*time.Second, func() error {
		_, err := cli.ReadFile(ctx, fifo)
		return err
	})
	stop, ok := errors.AsType[*diagnostic.ResultError](err)
	require.True(t, ok, "%v", err)
	assert.True(t, stop.Result.HasCode(diagnostic.E_CONTEXT_CANCELLED), "%v", err)
	require.ErrorContains(t, err, "read "+fifo+": stopped")
}
