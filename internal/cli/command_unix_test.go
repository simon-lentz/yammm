//go:build unix

package cli_test

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
)

// It signals its own process, so it runs alone.
func TestWithDiagnostics_ASignalFailsTheRunWithExitCode3(t *testing.T) {
	var stderr bytes.Buffer
	err := diagnose(t.Context(), io.Discard, &stderr, true, func(cmd *cobra.Command, _ []string, _ *cli.DiagnosticSink) error {
		if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
			return err
		}
		<-cmd.Context().Done()
		return nil
	})
	assert.Equal(t, cli.ExitRuntime, cli.ExitForError(err))
	assert.Equal(t, []clitest.Issue{{
		Severity: "error", Code: "E_COMMAND_FAILED", Message: "terminated signal received",
		Details: []clitest.Detail{{Key: "exit_code", Value: "3"}},
	}}, clitest.Issues(t, stderr.String()))
}

const blockedRunEnv = "YAMMM_CLI_BLOCKED_RUN"

// The first signal releases the signals, so a second ends a run that reads no context. A child process runs it.
func TestWithDiagnostics_ASecondSignalEndsARunThatReadsNoContext(t *testing.T) {
	if _, ok := os.LookupEnv(blockedRunEnv); ok {
		_ = diagnose(t.Context(), io.Discard, io.Discard, true, func(cmd *cobra.Command, _ []string, _ *cli.DiagnosticSink) error {
			fmt.Println("running")
			select {
			case <-cmd.Context().Done():
				fmt.Println("signalled")
				time.Sleep(time.Minute)
			case <-time.After(time.Minute):
			}
			return nil
		})
		return
	}
	t.Parallel()
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1") //nolint:gosec // runs this test binary again
	child.Env = append(os.Environ(), blockedRunEnv+"=1")
	out, err := child.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, child.Start())
	t.Cleanup(func() { _ = child.Process.Kill() })
	lines := bufio.NewReader(out)
	for _, want := range []string{"running\n", "signalled\n"} {
		line, err := lines.ReadString('\n')
		require.NoError(t, err)
		require.Equal(t, want, line)
		require.NoError(t, child.Process.Signal(syscall.SIGINT))
	}
	exitErr, ok := errors.AsType[*exec.ExitError](child.Wait())
	require.True(t, ok)
	status, ok := exitErr.Sys().(syscall.WaitStatus)
	require.True(t, ok)
	assert.True(t, status.Signaled(), exitErr)
	assert.Equal(t, syscall.SIGINT, status.Signal())
}
