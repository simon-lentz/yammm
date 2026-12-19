package cli_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
)

// The sink's noColor and isTTY parameters are two adjacent bools. Swapped, --no-color turns colour on when
// stderr is not a terminal, as here.
func TestWithDiagnostics_NoColorReachesTheRenderer(t *testing.T) {
	t.Parallel()
	r := clitest.Run(t, "--no-color", "validate", "testdata/invalid.yammm")
	assert.Equal(t, cli.ExitValidation, r.Code)
	assert.Contains(t, r.Stderr, "error[E_UNKNOWN_TYPE]")
	assert.NotContains(t, r.Stderr, "\x1b[")
}

func TestWithDiagnostics_AnUnclassifiedFailureExitsRuntime(t *testing.T) {
	t.Parallel()
	for _, asJSON := range []bool{false, true} {
		err := diagnose(t.Context(), io.Discard, io.Discard, asJSON, func(*cobra.Command, []string, *cli.DiagnosticSink) error {
			return errors.New("disk full")
		})
		code, classified := cli.ExitCode(err)
		assert.Equal(t, cli.ExitRuntime, code, "--json %v", asJSON)
		assert.True(t, classified, "--json %v", asJSON)
	}
}

func TestWithDiagnostics_APanicIsAnInternalFailure(t *testing.T) {
	t.Parallel()
	boom := func(*cobra.Command, []string, *cli.DiagnosticSink) error { panic("index \x1b[31mout of range") }

	t.Run("text", func(t *testing.T) {
		t.Parallel()
		var stderr bytes.Buffer
		err := diagnose(t.Context(), io.Discard, &stderr, false, boom)
		assert.Equal(t, cli.ExitRuntime, cli.ExitForError(err))
		message, stack, _ := strings.Cut(stderr.String(), "\n")
		assert.Equal(t, "error[E_INTERNAL]: internal error: index \u241b[31mout of range", message)
		assert.True(t, strings.HasPrefix(stack, "goroutine "), stack)
		assert.Equal(t, 1, strings.Count(stack, "[running]:"), stack)
		assert.False(t, strings.HasSuffix(stack, "\n\n"), "%q", stack)
	})

	t.Run("json", func(t *testing.T) {
		t.Parallel()
		var stderr bytes.Buffer
		err := diagnose(t.Context(), io.Discard, &stderr, true, boom)
		assert.Equal(t, cli.ExitRuntime, cli.ExitForError(err))
		issues := clitest.Issues(t, stderr.String())
		require.Len(t, issues, 1)
		assert.Equal(t, "E_INTERNAL", issues[0].Code)
		assert.Equal(t, "fatal", issues[0].Severity)
		assert.Equal(t, "internal error: index \x1b[31mout of range", issues[0].Message)
		assert.Contains(t, issues[0].Detail(diag.DetailKeyStackTrace), "goroutine ")
	})
}

// brokenWriter panics at its first write and counts every write.
type brokenWriter struct{ writes int }

func (w *brokenWriter) Write(p []byte) (int, error) {
	w.writes++
	if w.writes == 1 {
		panic("render")
	}
	return len(p), nil
}

// The panic leaves the closing render, so its sink is closed and writes nothing more.
func TestWithDiagnostics_APanicInTheClosingRenderIsReturned(t *testing.T) {
	t.Parallel()
	for _, asJSON := range []bool{false, true} {
		var stderr brokenWriter
		err := diagnose(t.Context(), io.Discard, &stderr, asJSON, func(_ *cobra.Command, _ []string, sink *cli.DiagnosticSink) error {
			sink.Add(oneIssue(diag.Warning, diag.E_INTERNAL, "a warning"))
			return nil
		})
		require.EqualError(t, err, "internal error: render", "--json %v", asJSON)
		assert.Equal(t, cli.ExitRuntime, cli.ExitForError(err), "--json %v", asJSON)
		assert.Equal(t, 1, stderr.writes, "--json %v", asJSON)
	}
}

// stalledPipe returns a pipe nobody reads. A write still waiting after 10 s fails, so a run that does not stop
// it fails its test.
func stalledPipe(t *testing.T) (r, w *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	require.NoError(t, err)
	expired := time.AfterFunc(10*time.Second, func() { _ = r.Close() })
	t.Cleanup(func() {
		expired.Stop()
		_ = r.Close()
		_ = w.Close()
	})
	return r, w
}

func TestWithDiagnostics_TheRunsEndStopsAWriteOfStandardOutput(t *testing.T) {
	t.Parallel()
	_, w := stalledPipe(t)
	ctx, cancel := context.WithCancelCause(t.Context())
	time.AfterFunc(100*time.Millisecond, func() { cancel(errors.New("stopped")) })
	var stderr bytes.Buffer
	err := diagnose(ctx, cli.NewStdout(w), &stderr, true, func(cmd *cobra.Command, _ []string, _ *cli.DiagnosticSink) error {
		_, _ = cmd.OutOrStdout().Write(make([]byte, 1<<20))
		return nil
	})
	assert.Equal(t, cli.ExitRuntime, cli.ExitForError(err))
	assert.Equal(t, []clitest.Issue{{
		Severity: "fatal", Code: "E_CONTEXT_CANCELLED", Message: "write standard output: stopped",
	}}, clitest.Issues(t, stderr.String()))
}

// A text flush to a stream nobody reads is abandoned at the run's end, and the sink writes nothing more.
func TestWithDiagnostics_TheRunsEndStopsAFlushOfDiagnostics(t *testing.T) {
	t.Parallel()
	r, w := stalledPipe(t)
	// The run ends once the flush is writing: a flush that starts after the end writes directly.
	ctx, cancel := context.WithCancelCause(t.Context())
	go func() {
		if _, err := r.Read(make([]byte, 1)); err == nil {
			cancel(errors.New("stopped"))
		}
	}()
	c := diag.NewCollector(diag.NoLimit)
	for i := range 2000 {
		c.Collect(diag.NewIssue(diag.Warning, diag.E_INTERNAL, fmt.Sprintf("warning %d %s", i, strings.Repeat("x", 80))).Build())
	}
	start := time.Now()
	err := diagnose(ctx, io.Discard, w, false, func(_ *cobra.Command, _ []string, sink *cli.DiagnosticSink) error {
		for range 2 {
			sink.Add(c.Result())
			sink.Flush()
		}
		return nil
	})
	assert.Equal(t, cli.ExitRuntime, cli.ExitForError(err))
	// stalledPipe frees a write that waits only after ten seconds.
	assert.Less(t, time.Since(start), 5*time.Second)
}
