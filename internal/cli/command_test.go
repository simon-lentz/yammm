package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/simon-lentz/yammm/diag"
)

// It signals its own process, so it runs alone.
func TestWithDiagnostics_ASignalFailsTheRunWithExitCode3(t *testing.T) {
	var stderr bytes.Buffer
	cmd := jsonCommand(&stderr)
	err := WithDiagnostics(func(cmd *cobra.Command, _ []string, _ *DiagnosticSink) error {
		signalSelf(t, syscall.SIGTERM)
		<-cmd.Context().Done()
		return nil
	})(cmd, nil)
	if code := ExitForError(err); code != ExitRuntime {
		t.Errorf("exit %d, want %d", code, ExitRuntime)
	}
	doc := stderr.String()
	if !strings.Contains(doc, "terminated signal received") || !strings.Contains(doc, `{"key":"exit_code","value":"3"}`) {
		t.Errorf("the document does not state the signal with exit code 3:\n%s", doc)
	}
}

const blockedRunEnv = "YAMMM_CLI_BLOCKED_RUN"

// The first signal releases the signals, so a second ends a run that reads no context. A child process runs it.
func TestWithDiagnostics_ASecondSignalEndsARunThatReadsNoContext(t *testing.T) {
	if _, ok := os.LookupEnv(blockedRunEnv); ok {
		var stderr bytes.Buffer
		_ = WithDiagnostics(func(*cobra.Command, []string, *DiagnosticSink) error {
			fmt.Println("running")
			time.Sleep(time.Minute)
			return nil
		})(jsonCommand(&stderr), nil)
		return
	}
	if runtime.GOOS == "windows" {
		t.Skip("Windows sends no signal to another process")
	}
	t.Parallel()
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1") //nolint:gosec // runs this test binary again
	child.Env = append(os.Environ(), blockedRunEnv+"=1")
	out, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Process.Kill() })
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "running\n" {
		t.Fatalf("the child's first line = %q, %v", line, err)
	}
	if err := child.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if err := child.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatalf("the child did not outlive the first signal: %v", err)
	}
	err = child.Wait()
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		t.Fatalf("the child exited %v, want death by SIGINT", err)
	}
	if ws, ok := exitErr.Sys().(syscall.WaitStatus); !ok || !ws.Signaled() || ws.Signal() != syscall.SIGINT {
		t.Errorf("the child exited %v, want death by SIGINT", err)
	}
}

// returnsWithin returns call's value, and fails t when call has not returned after d.
func returnsWithin[T any](t *testing.T, d time.Duration, call func() T) T {
	t.Helper()
	done := make(chan T, 1)
	go func() { done <- call() }()
	select {
	case v := <-done:
		return v
	case <-time.After(d):
		t.Fatalf("the call outlived %v", d)
		var zero T
		return zero
	}
}

// stalledPipe returns a pipe the test reads at most a byte of. Closing it at cleanup ends a write left waiting.
func stalledPipe(t *testing.T) (r, w *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = r.Close()
		_ = w.Close()
	})
	return r, w
}

// stopSoon returns a copy of t's context that ends with cause "stopped" 100 ms later.
func stopSoon(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancelCause(t.Context())
	time.AfterFunc(100*time.Millisecond, func() { cancel(errors.New("stopped")) })
	return ctx
}

// A pipe's write waits until its reader reads, and the run's end stops the wait.
func TestWithDiagnostics_TheRunsEndStopsAWriteOfStandardOutput(t *testing.T) {
	t.Parallel()
	var stderr bytes.Buffer
	cmd := jsonCommand(&stderr)
	_, w := stalledPipe(t)
	cmd.SetOut(NewStdout(w))
	cmd.SetContext(stopSoon(t))
	err := returnsWithin(t, 10*time.Second, func() error {
		return WithDiagnostics(func(cmd *cobra.Command, _ []string, _ *DiagnosticSink) error {
			_, _ = cmd.OutOrStdout().Write(make([]byte, 1<<20))
			return nil
		})(cmd, nil)
	})
	if code := ExitForError(err); code != ExitRuntime {
		t.Errorf("exit %d, want %d", code, ExitRuntime)
	}
	want := `"code":"E_CONTEXT_CANCELLED","message":"write standard output: stopped"`
	if !strings.Contains(stderr.String(), want) || strings.Contains(stderr.String(), "E_COMMAND_FAILED") {
		t.Errorf("the document does not state the stopped write alone:\n%s", stderr.String())
	}
}

// A text flush to a stream nobody reads is abandoned at the run's end, and the sink writes nothing more.
func TestWithDiagnostics_TheRunsEndStopsAFlushOfDiagnostics(t *testing.T) {
	t.Parallel()
	r, w := stalledPipe(t)
	cmd := jsonCommand(w)
	if err := cmd.Flags().Set("json", "false"); err != nil {
		t.Fatal(err)
	}
	// The run ends once the flush is writing: a flush that starts after the end writes directly.
	ctx, cancel := context.WithCancelCause(t.Context())
	go func() {
		if _, err := r.Read(make([]byte, 1)); err == nil {
			cancel(errors.New("stopped"))
		}
	}()
	cmd.SetContext(ctx)
	c := diag.NewCollector(diag.NoLimit)
	for i := range 2000 {
		c.Collect(diag.NewIssue(diag.Warning, diag.E_INTERNAL, fmt.Sprintf("warning %d %s", i, strings.Repeat("x", 80))).Build())
	}
	err := returnsWithin(t, 10*time.Second, func() error {
		return WithDiagnostics(func(_ *cobra.Command, _ []string, sink *DiagnosticSink) error {
			sink.Add(c.Result())
			sink.Flush()
			return nil
		})(cmd, nil)
	})
	if code := ExitForError(err); code != ExitRuntime {
		t.Errorf("exit %d, want %d", code, ExitRuntime)
	}
}
