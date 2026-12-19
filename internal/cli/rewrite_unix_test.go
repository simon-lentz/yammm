//go:build unix && !aix && !solaris

package cli_test

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
)

// No writer is attached, so a blocking open would wait for one. A FIFO no read permission opens is still the
// file the command names twice.
func TestCheckRewrite_JudgesAFIFOByTheFileItIs(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	fifo, link, writeOnly := filepath.Join(dir, "pipe"), filepath.Join(dir, "link.ys"), filepath.Join(dir, "write_only")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	require.NoError(t, syscall.Mkfifo(writeOnly, 0o200))
	symlink(t, fifo, link)
	for _, c := range []struct{ name, write, read string }{
		{"a FIFO written back", fifo, fifo},
		{"a FIFO written back through a link to it", fifo, link},
		{"a link to a FIFO written back to the FIFO", link, fifo},
		{"a FIFO open only for writing", writeOnly, writeOnly},
	} {
		assert.ErrorContains(t, cli.CheckRewrite(c.write, c.read), "names a stream", c.name)
	}
}

// No rename can stand in for a socket, as for a FIFO.
func TestCheckRewrite_ASocketIsAStream(t *testing.T) {
	t.Parallel()
	dir, err := os.MkdirTemp("", "s") //nolint:usetesting // a socket's path must fit sun_path (104 bytes on darwin), and a t.TempDir path can be longer
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, os.RemoveAll(dir)) })
	sock := filepath.Join(dir, "sock")
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", sock)
	if err != nil {
		t.Skipf("unix sockets unavailable: %v", err)
	}
	defer l.Close()
	require.ErrorContains(t, cli.CheckRewrite(sock, sock), "names a stream")
}

func TestCheckRewrite_QuotesAStreamThatIsNotUTF8(t *testing.T) {
	t.Parallel()
	fifo := filepath.Join(t.TempDir(), "f\xff.ys")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	err := cli.CheckRewrite(fifo, fifo)
	require.ErrorContains(t, err, strconv.Quote(fifo))
	assert.NotContains(t, err.Error(), fifo)
}
