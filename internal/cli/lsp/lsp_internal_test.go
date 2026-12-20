package lsp

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/lsp"
)

func TestOpenLog_EachLevelKeepsTheLevelsAboveIt(t *testing.T) {
	t.Parallel()
	levels := []slog.Level{levelTrace, slog.LevelDebug, slog.LevelInfo, slog.LevelWarn, slog.LevelError}
	for i, level := range []string{"trace", "debug", "info", "warn", "error"} {
		var stderr bytes.Buffer
		logger, closeLog, err := openLog(&stderr, level, "")
		require.NoError(t, err)
		for _, l := range levels {
			logger.Log(t.Context(), l, "a line")
		}
		closeLog()
		assert.Equal(t, len(levels)-i, strings.Count(stderr.String(), "\n"), "%s:\n%s", level, stderr.String())
	}
}

func TestSessionEnd(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		err  error
		want int
	}{
		{"a clean end", nil, cli.ExitOK},
		{"exit without shutdown", lsp.ErrExitWithoutShutdown, cli.ExitValidation},
		{"EOF", io.EOF, cli.ExitOK},
		{"wrapped EOF", fmt.Errorf("read stdin: %w", io.EOF), cli.ExitOK},
		{"closed file", os.ErrClosed, cli.ExitOK},
		{"wrapped closed file", fmt.Errorf("read: %w", os.ErrClosed), cli.ExitOK},
		{"EOF in the message alone", errors.New("Content-Length \"EOF\" is not a length"), cli.ExitRuntime},
		{"unexpected EOF", io.ErrUnexpectedEOF, cli.ExitRuntime},
		{"another failure", errors.New("decode message: invalid content length"), cli.ExitRuntime},
		{"permission denied", os.ErrPermission, cli.ExitRuntime},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := sessionEnd(slog.New(slog.DiscardHandler), tt.err)
			assert.Equal(t, tt.want, cli.ExitForError(err))
			if tt.want == cli.ExitOK {
				require.NoError(t, err)
			}
		})
	}
}
