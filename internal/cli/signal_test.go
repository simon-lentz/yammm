package cli_test

import (
	"context"
	"errors"
	"io"
	"os"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
)

// runCommand runs body in a diagnosing command whose context is parent's copy. It returns that context and the
// command's error.
func runCommand(parent context.Context, body func(ctx context.Context)) (context.Context, error) {
	var ctx context.Context
	cmd := &cobra.Command{}
	cmd.SetContext(parent)
	cmd.SetErr(io.Discard)
	err := cli.WithDiagnostics(func(cmd *cobra.Command, _ []string, _ *cli.DiagnosticSink) error {
		ctx = cmd.Context()
		body(ctx)
		return nil
	})(cmd, nil)
	return ctx, err
}

// It signals its own process, so it runs alone.
func TestSignal_CancelsTheRunAndIsItsFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows delivers no signal a process sends itself")
	}
	ctx, err := runCommand(t.Context(), func(ctx context.Context) {
		p, err := os.FindProcess(os.Getpid())
		require.NoError(t, err)
		require.NoError(t, p.Signal(syscall.SIGTERM))
		<-ctx.Done()
	})
	require.EqualError(t, err, "terminated signal received")
	assert.Equal(t, cli.ExitRuntime, cli.ExitForError(err))
	assert.EqualError(t, context.Cause(ctx), "terminated signal received")
}

func TestSignal_ARunWithoutOneSucceedsAndEndsItsContext(t *testing.T) {
	t.Parallel()
	ctx, err := runCommand(t.Context(), func(ctx context.Context) { assert.NoError(t, ctx.Err()) })
	require.NoError(t, err)
	require.Error(t, ctx.Err(), "the run's context is still live")
}

// causeList is an error type == cannot compare.
type causeList []string

func (c causeList) Error() string { return strings.Join(c, ", ") }

func TestSignal_ACancelledParentIsNone(t *testing.T) {
	t.Parallel()
	parent, cancel := context.WithCancelCause(t.Context())
	ctx, err := runCommand(parent, func(ctx context.Context) {
		cancel(causeList{"parent"})
		<-ctx.Done()
	})
	require.NoError(t, err)
	cause, ok := errors.AsType[causeList](context.Cause(ctx))
	require.True(t, ok, "%v", context.Cause(ctx))
	assert.Equal(t, causeList{"parent"}, cause)
}
