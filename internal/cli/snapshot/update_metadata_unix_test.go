//go:build unix && !aix && !solaris

package snapshot_test

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
)

// The bytes a writer waits to send stay for the next reader.
func TestUpdateMetadata_RefusesAFIFOBeforeReadingIt(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(validSnapshot)
	require.NoError(t, err)
	fifo := filepath.Join(t.TempDir(), "pipe.ys")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	// opened closes once a reader attaches.
	opened := make(chan struct{})
	sent := make(chan error, 1)
	go func() {
		w, err := os.OpenFile(fifo, os.O_WRONLY, 0)
		close(opened)
		if err != nil {
			sent <- err
			return
		}
		_, err = w.Write(content)
		sent <- errors.Join(err, w.Close())
	}()

	r := clitest.Run(t, "snapshot", "update-metadata", "--set", "k=v", fifo)

	assert.Equal(t, cli.ExitRuntime, r.Code, r.Stderr)
	select {
	case <-opened:
		require.Fail(t, "the command opened the FIFO it refuses")
	default:
	}
	got, err := os.ReadFile(fifo)
	require.NoError(t, err)
	require.NoError(t, <-sent)
	assert.Equal(t, string(content), string(got))
}
