//go:build unix && !aix && !solaris

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/simon-lentz/yammm/internal/cli"
)

// startOnFIFO starts name with args, each "FIFO" replaced by the path of a new FIFO, and returns the process,
// its stderr, the FIFO's write end, open once the process holds the FIFO for reading, and the FIFO's path.
func startOnFIFO(t *testing.T, name string, args ...string) (*exec.Cmd, *bytes.Buffer, *os.File, string) {
	t.Helper()
	fifo := filepath.Join(t.TempDir(), "in.yammm")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	args = slices.Clone(args)
	for i, a := range args {
		if a == "FIFO" {
			args[i] = fifo
		}
	}
	cmd := exec.CommandContext(t.Context(), name, args...)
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
			return cmd, &stderr, w, fifo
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

// stopDocument returns the issues of a run sig stopped in what: one cancellation and the signal.
func stopDocument(sig syscall.Signal, what string) []string {
	received := sig.String() + " signal received"
	return []string{
		"E_COMMAND_FAILED " + received + " exit_code=3",
		"E_CONTEXT_CANCELLED " + what + ": " + received + " exit_code=",
	}
}

// checkStopped waits for cmd, which sig stopped, and checks it exits 3 with the issues want.
func checkStopped(t *testing.T, cmd *exec.Cmd, stderr *bytes.Buffer, want []string) {
	t.Helper()
	waitExit(t, cmd, 10*time.Second)
	if code := cmd.ProcessState.ExitCode(); code != cli.ExitRuntime {
		t.Errorf("%v, want exit %d\n%s", cmd.ProcessState, cli.ExitRuntime, stderr)
	}
	var got []string
	for _, iss := range decodeDocument(t, stderr.String()).Issues {
		exit, _ := iss.detail("exit_code")
		got = append(got, iss.Code+" "+iss.Message+" exit_code="+exit)
	}
	slices.Sort(got)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("the document's issues (-want +got):\n%s", diff)
	}
}

// stopFixtures writes a schema, a data file and a snapshot of them, and returns their paths.
func stopFixtures(t *testing.T) (schema, data, snap string) {
	t.Helper()
	dir := t.TempDir()
	schema, data, snap = filepath.Join(dir, "s.yammm"), filepath.Join(dir, "d.json"), filepath.Join(dir, "s.ys")
	if err := os.WriteFile(schema, []byte(fifoSchema), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(data, []byte(`{"T": [{"id": "6ba7b810-9dad-11d1-80b4-00c04fd430c8"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(t.Context(), "yammm", "snapshot", "save", schema, data, "-o", snap).CombinedOutput(); err != nil {
		t.Fatalf("snapshot save: %v\n%s", err, out)
	}
	return schema, data, snap
}

// A run a signal stops while it waits to read an operand writes its document and exits 3.
func TestRun_ASignalStopsARunWaitingOnItsOperand(t *testing.T) {
	t.Parallel()
	schema, data, snap := stopFixtures(t)
	for _, args := range [][]string{
		{"fmt", "FIFO"},
		{"fmt", schema, "FIFO", schema},
		{"check", schema, "FIFO"},
		{"check", schema, data, "FIFO"},
		{"snapshot", "save", schema, data, "--into", "FIFO", "-o", snap + ".out"},
		{"snapshot", "verify", schema, "FIFO"},
		{"snapshot", "info", "FIFO"},
		{"snapshot", "info", "--header-only", "FIFO"},
	} {
		for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
			t.Run(strings.Join(args, " ")+"/"+sig.String(), func(t *testing.T) {
				t.Parallel()
				cmd, stderr, _, fifo := startOnFIFO(t, "yammm", append([]string{"--json"}, args...)...)
				if err := cmd.Process.Signal(sig); err != nil {
					t.Fatal(err)
				}
				checkStopped(t, cmd, stderr, stopDocument(sig, "read "+fifo))
			})
		}
	}
}

// bigSchema writes a schema whose formatted or generated text fills any pipe's buffer.
func bigSchema(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("schema \"big\"\n")
	for i := range 3000 {
		fmt.Fprintf(&b, "\ntype T%d {\n\tid String primary\n\tname String required\n}\n", i)
	}
	path := filepath.Join(t.TempDir(), "big.yammm")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// A run a signal stops while its write of standard output waits on a reader writes its document and exits 3.
func TestRun_ASignalStopsAWriteOfStandardOutput(t *testing.T) {
	t.Parallel()
	big := bigSchema(t)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	cmd := exec.CommandContext(t.Context(), "yammm", "--json", "fmt", big)
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = w, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	// A byte read means the run is writing, so its signals are installed; nothing reads after it.
	if _, err := r.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	checkStopped(t, cmd, &stderr, stopDocument(syscall.SIGTERM, "write standard output"))
}

// bigData writes data of schema s's type T whose snapshot fills any pipe's buffer.
func bigData(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	b.WriteString(`{"T": [`)
	for i := range 5000 {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"id": "00000000-0000-4000-8000-%012d"}`, i)
	}
	b.WriteString("]}")
	path := filepath.Join(t.TempDir(), "big.json")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// A run a signal stops while its write through a FIFO waits on the reader writes its document and exits 3.
func TestRun_ASignalStopsAWriteThroughAFIFO(t *testing.T) {
	t.Parallel()
	schema, _, _ := stopFixtures(t)
	big, data := bigSchema(t), bigData(t)
	for _, args := range [][]string{
		{"gen", "--to", "md", "-o", "FIFO", big},
		{"snapshot", "save", schema, data, "-o", "FIFO"},
	} {
		t.Run(strings.Join(args[:2], " "), func(t *testing.T) {
			t.Parallel()
			fifo := filepath.Join(t.TempDir(), "out")
			if err := syscall.Mkfifo(fifo, 0o600); err != nil {
				t.Fatal(err)
			}
			rfd, err := syscall.Open(fifo, syscall.O_RDONLY|syscall.O_NONBLOCK, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer syscall.Close(rfd)
			args = slices.Clone(args)
			args[slices.Index(args, "FIFO")] = fifo
			cmd := exec.CommandContext(t.Context(), "yammm", append([]string{"--json"}, args...)...) //nolint:gosec // the tests name the command
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = cmd.Process.Kill() })
			// A byte read means the run is writing, so its signals are installed; nothing reads after it.
			deadline := time.Now().Add(30 * time.Second)
			for {
				n, err := syscall.Read(rfd, make([]byte, 1))
				if n == 1 {
					break
				}
				if (err != nil && !errors.Is(err, syscall.EAGAIN)) || time.Now().After(deadline) {
					t.Fatalf("read the FIFO: %d, %v\n%s", n, err, &stderr)
				}
				time.Sleep(5 * time.Millisecond)
			}
			if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			checkStopped(t, cmd, &stderr, stopDocument(syscall.SIGTERM, "write "+fifo))
		})
	}
}

// A text document states a stopped read, and the signal after it.
func TestRun_ATextDocumentStatesAStoppedRead(t *testing.T) {
	t.Parallel()
	schema, _, _ := stopFixtures(t)
	for _, args := range [][]string{{"fmt", "FIFO"}, {"fmt", schema, "FIFO", schema}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			cmd, stderr, _, fifo := startOnFIFO(t, "yammm", args...)
			if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			waitExit(t, cmd, 10*time.Second)
			if code := cmd.ProcessState.ExitCode(); code != cli.ExitRuntime {
				t.Errorf("%v, want exit %d", cmd.ProcessState, cli.ExitRuntime)
			}
			for _, want := range []string{"[E_CONTEXT_CANCELLED]: read " + fifo + ": terminated signal received", "error: terminated signal received"} {
				if !strings.Contains(stderr.String(), want) {
					t.Errorf("the document does not state %q:\n%s", want, stderr)
				}
			}
		})
	}
}

// A run whose text diagnostics wait on a reader ends at the first signal, with exit 3.
func TestRun_ASignalEndsARunWhoseDiagnosticsWaitOnAReader(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	args := []string{"fmt"}
	for i := range 1000 {
		path := filepath.Join(dir, fmt.Sprintf("e%d.yammm", i))
		if err := os.WriteFile(path, []byte("schema \"e\"\n\ntype {\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, path)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	cmd := exec.CommandContext(t.Context(), "yammm", args...)
	cmd.Stderr = w
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	// A byte read means the run is flushing, so its signals are installed; nothing reads after it.
	if _, err := r.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	waitExit(t, cmd, 10*time.Second)
	if code := cmd.ProcessState.ExitCode(); code != cli.ExitRuntime {
		t.Errorf("%v, want exit %d", cmd.ProcessState, cli.ExitRuntime)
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
	cmd, stderr, w, _ := startOnFIFO(t, "sh", "-c", `trap "" INT; exec "$0" "$@"`, yammm, "--json", "fmt", "FIFO")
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
