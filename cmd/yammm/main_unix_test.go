//go:build unix && !aix && !solaris

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/simon-lentz/yammm/internal/cli"
)

// startOnFIFO starts name with args and the path of a new FIFO appended, and returns the process, its stderr
// and the FIFO's write end, open once the process holds the FIFO for reading.
func startOnFIFO(t *testing.T, name string, args ...string) (*exec.Cmd, *bytes.Buffer, *os.File) {
	t.Helper()
	fifo := filepath.Join(t.TempDir(), "in.yammm")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), name, append(args, fifo)...) //nolint:gosec // the tests name the command
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	// A writer's non-blocking open fails with ENXIO until a reader holds the FIFO.
	deadline := time.Now().Add(30 * time.Second)
	for {
		w, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		if err == nil {
			t.Cleanup(func() { _ = w.Close() })
			return cmd, &stderr, w
		}
		if !errors.Is(err, syscall.ENXIO) || time.Now().After(deadline) {
			t.Fatalf("open the FIFO's write end: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitSignaled waits for cmd and reports whether a signal sig ended it.
func waitSignaled(t *testing.T, cmd *exec.Cmd, sig syscall.Signal) bool {
	t.Helper()
	err := cmd.Wait()
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		return false
	}
	ws, ok := exitErr.Sys().(syscall.WaitStatus)
	return ok && ws.Signaled() && ws.Signal() == sig
}

const fifoSchema = "schema \"s\"\n\ntype T {\n\tid UUID primary\n}\n"

// waitExit waits for cmd and fails the test when it outlives bound.
func waitExit(t *testing.T, cmd *exec.Cmd, bound time.Duration) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(bound):
		t.Fatalf("the process outlived %v", bound)
	}
}

// A run a signal stops writes its document and exits 3, the exit code the document states.
func TestRun_ASignalExitsRuntimeWithTheDocument(t *testing.T) {
	t.Parallel()
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			t.Parallel()
			cmd, stderr, w := startOnFIFO(t, "yammm", "--json", "fmt")
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			// The run reads no context, so it ends once its input does.
			time.Sleep(300 * time.Millisecond)
			if _, err := w.WriteString(fifoSchema); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			waitExit(t, cmd, 30*time.Second)
			if code := cmd.ProcessState.ExitCode(); code != cli.ExitRuntime {
				t.Errorf("%v, want exit %d\n%s", cmd.ProcessState, cli.ExitRuntime, stderr)
			}
			doc := decodeDocument(t, stderr.String())
			if len(doc.Issues) != 1 || doc.Issues[0].Code != "E_COMMAND_FAILED" || !strings.Contains(doc.Issues[0].Message, "signal received") {
				t.Fatalf("the document must state the signal: %+v", doc.Issues)
			}
			if exit, ok := doc.Issues[0].detail("exit_code"); !ok || exit != "3" {
				t.Errorf("the exit_code detail = %q (present %v), want 3", exit, ok)
			}
		})
	}
}

// A second signal ends a run blocked on its input at once, writing nothing.
func TestRun_ASecondSignalKillsAtOnce(t *testing.T) {
	t.Parallel()
	cmd, stderr, _ := startOnFIFO(t, "yammm", "--json", "fmt")
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	signaled := make(chan bool, 1)
	go func() { signaled <- waitSignaled(t, cmd, syscall.SIGINT) }()
	select {
	case ok := <-signaled:
		if !ok || stderr.Len() != 0 {
			t.Errorf("the process did not die of SIGINT writing nothing: %v\n%s", cmd.ProcessState, stderr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the process outlived the second signal")
	}
}

// The signals are released before the document is written, so a signal then takes its default action.
func TestRun_ASignalWhileTheDocumentIsWrittenEndsTheRunAtOnce(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	schema := filepath.Join(dir, "p.yammm")
	if err := os.WriteFile(schema, []byte("schema \"p\"\n\ntype P {\n\tid String primary\n\tname String required\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var data strings.Builder
	data.WriteString(`{"P": [`)
	for i := range 5000 {
		if i > 0 {
			data.WriteString(",")
		}
		fmt.Fprintf(&data, `{"id": "p%d"}`, i)
	}
	data.WriteString("]}")
	dataPath := filepath.Join(dir, "d.json")
	if err := os.WriteFile(dataPath, []byte(data.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	cmd := exec.CommandContext(t.Context(), "yammm", "--json", "check", schema, dataPath)
	cmd.Stderr = w
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	// Nothing reads r, so the document's write blocks once the run has ended.
	time.Sleep(3 * time.Second)
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	done := make(chan bool, 1)
	go func() { done <- waitSignaled(t, cmd, syscall.SIGINT) }()
	select {
	case signaled := <-done:
		if !signaled {
			t.Errorf("the process did not die of SIGINT: %v", cmd.ProcessState)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the process outlived the signal")
	}
}

// help, --version and a completion script take a signal's default action.
func TestRun_ASignalEndsCobrasOwnOutput(t *testing.T) {
	t.Parallel()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, fd := range fds {
		for _, opt := range []int{syscall.SO_SNDBUF, syscall.SO_RCVBUF} {
			if err := syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, opt, 1024); err != nil {
				t.Fatal(err)
			}
		}
	}
	w, r := os.NewFile(uintptr(fds[0]), "w"), os.NewFile(uintptr(fds[1]), "r")
	defer r.Close()
	cmd := exec.CommandContext(t.Context(), "yammm", "completion", "bash")
	cmd.Stdout = w
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	// Nothing reads r, so the script's write blocks.
	time.Sleep(500 * time.Millisecond)
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	done := make(chan bool, 1)
	go func() { done <- waitSignaled(t, cmd, syscall.SIGTERM) }()
	select {
	case signaled := <-done:
		if !signaled {
			t.Errorf("the process did not die of SIGTERM: %v", cmd.ProcessState)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the process outlived the signal")
	}
}

// SIGINT the process starts with ignored stays ignored.
func TestRun_AnIgnoredInterruptStaysIgnored(t *testing.T) {
	t.Parallel()
	yammm, err := exec.LookPath("yammm")
	if err != nil {
		t.Fatal(err)
	}
	cmd, stderr, w := startOnFIFO(t, "sh", "-c", `trap "" INT; exec "$0" "$@"`, yammm, "--json", "fmt")
	// The FIFO is held by the exec'd process, after the shell set the disposition.
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteString(fifoSchema); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("exit: %v, want 0\n%s", err, stderr)
	}
}

// A closed pipe fails the write of standard output, and the run reports it, where SIGPIPE would end the process.
func TestRun_AClosedStandardOutputExitsRuntimeWithTheDocument(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"--json", "gen", "--to", "md", "testdata/valid.yammm"},
		{"--json", "--help"},
		{"gen", "--to", "md", "testdata/valid.yammm"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), "yammm", args...)
			var stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = w, &stderr
			err = cmd.Run()
			_ = w.Close()
			if code := cmd.ProcessState.ExitCode(); code != cli.ExitRuntime {
				t.Fatalf("%v, want exit %d\n%s", err, cli.ExitRuntime, stderr.String())
			}
			if args[0] != "--json" {
				if !strings.Contains(stderr.String(), "error: write standard output: broken pipe") {
					t.Errorf("stderr does not state the failed write:\n%s", stderr.String())
				}
				return
			}
			doc := decodeDocument(t, stderr.String())
			if len(doc.Issues) != 1 || doc.Issues[0].Code != "E_COMMAND_FAILED" || !strings.Contains(doc.Issues[0].Message, "write standard output: broken pipe") {
				t.Errorf("the document must state the failed write: %+v", doc.Issues)
			}
		})
	}
}
