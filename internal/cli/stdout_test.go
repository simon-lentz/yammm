package cli_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
)

func TestStdout_KeepsTheFirstWriteError(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	good := cli.NewStdout(&buf)
	_, err := good.Write([]byte("x"))
	require.NoError(t, err)
	require.NoError(t, good.Err())
	assert.Equal(t, "x", buf.String())

	w := &failingOnce{err: errors.New("first")}
	failed := cli.NewStdout(w)
	for range 2 {
		_, err := failed.Write([]byte("a"))
		require.ErrorIs(t, err, w.err)
		assert.Equal(t, 1, w.calls)
	}
	require.ErrorIs(t, failed.Err(), w.err)
	assert.Equal(t, cli.ExitRuntime, cli.ExitForError(failed.Err()))
}

// failingOnce is a writer whose first write fails with err and whose later writes succeed.
type failingOnce struct {
	err   error
	calls int
}

func (w *failingOnce) Write(p []byte) (int, error) {
	w.calls++
	if w.calls == 1 {
		return 0, w.err
	}
	return len(p), nil
}
