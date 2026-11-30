//go:build darwin || linux

package cli

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

const stderrStreamEnv = "YAMMM_CLI_STDERR_STREAM"

// TestWriteFile_StandardErrorContinuesItsStream holds a write to /dev/stderr,
// whose descriptor a shell opened with `2>log` and so without O_APPEND, to the
// descriptor's own offset: output written to standard error before and after
// the payload keeps its order and loses nothing. The child process owns the
// redirected descriptor, so this test's own output is never in the file.
func TestWriteFile_StandardErrorContinuesItsStream(t *testing.T) {
	if _, ok := os.LookupEnv(stderrStreamEnv); ok {
		if _, err := os.Stderr.WriteString(earlierOutput); err != nil {
			t.Fatal(err)
		}
		if err := WriteFile("/dev/stderr", []byte(targetPayload)); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stderr.WriteString("later output\n"); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Parallel()
	logPath := filepath.Join(t.TempDir(), "log")
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestWriteFile_StandardErrorContinuesItsStream$", "-test.count=1") //nolint:gosec // runs this test binary again
	child.Env = append(os.Environ(), stderrStreamEnv+"=1")
	child.Stdout, child.Stderr = &out, log
	runErr := child.Run()
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	if runErr != nil {
		t.Fatalf("the child failed: %v\n%s", runErr, out.String())
	}
	if got, _ := os.ReadFile(logPath); string(got) != earlierOutput+targetPayload+"later output\n" {
		t.Errorf("standard error's file holds %q, want %q: the payload must continue the stream", got, earlierOutput+targetPayload+"later output\n")
	}
}

// TestCheckOutput_HoldsNoDescriptor holds CheckOutput and CheckRewrite to
// closing what their walk opens: many calls leave the process's descriptor
// count where it was.
func TestCheckOutput_HoldsNoDescriptor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out.json")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	before := openDescriptors(t)
	for range 64 {
		_ = CheckOutput(path, FormatJSON)
		_ = CheckRewrite(path, path)
	}
	if after := openDescriptors(t); after > before+4 {
		t.Errorf("open descriptors went from %d to %d over 64 checks", before, after)
	}
}

// openDescriptors counts the process's open descriptors.
func openDescriptors(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/dev/fd")
	if err != nil {
		t.Skipf("/dev/fd cannot be read: %v", err)
	}
	return len(entries)
}

const otherTableEnv = "YAMMM_CLI_OTHER_TABLE"

// TestWriteFile_AnotherProcessesDescriptorIsAppendedTo holds a write through
// another process's descriptor table, Linux's /proc/<pid>/fd/N, to appending:
// that descriptor is not this process's to write at its offset, so the file
// keeps what the other process wrote.
func TestWriteFile_AnotherProcessesDescriptorIsAppendedTo(t *testing.T) {
	if _, ok := os.LookupEnv(otherTableEnv); ok {
		held := os.NewFile(3, "held")
		if _, err := held.WriteString(earlierOutput); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stdout.WriteString("ready\n"); err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}
	if runtime.GOOS != "linux" {
		t.Skip("only Linux names another process's descriptors by path")
	}
	t.Parallel()
	path := filepath.Join(t.TempDir(), "held.txt")
	held, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestWriteFile_AnotherProcessesDescriptorIsAppendedTo$", "-test.count=1") //nolint:gosec // runs this test binary again
	child.Env = append(os.Environ(), otherTableEnv+"=1")
	child.ExtraFiles = []*os.File{held}
	stdin, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || line != "ready\n" {
		t.Fatalf("the child did not get ready: %q, %v", line, err)
	}
	writeErr := WriteFile(fmt.Sprintf("/proc/%d/fd/3", child.Process.Pid), []byte(targetPayload))
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := child.Wait(); err != nil {
		t.Fatalf("the child failed: %v", err)
	}
	if writeErr != nil {
		t.Fatalf("WriteFile through the other process's descriptor: %v", writeErr)
	}
	if got, _ := os.ReadFile(path); string(got) != earlierOutput+targetPayload {
		t.Errorf("the file holds %q, want the other process's output, then the payload", got)
	}
}

// TestWriteFile_HoldsNoDescriptor holds every route of WriteFile and
// WrittenNames to closing what its walk opens: a write through a device, a
// chain of links, a link into a missing directory, a loop and, where the host
// makes one, an empty link leave the descriptor count where it was.
func TestWriteFile_HoldsNoDescriptor(t *testing.T) {
	dir := t.TempDir()
	links := map[string]string{"null": "/dev/null", "chain": "chain2", "chain2": "x.ys", "absent": filepath.Join(dir, "absent", "x.ys"), "loop": "loop"}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	paths := []string{"null", "chain", "absent", "loop"}
	if os.Symlink("", filepath.Join(dir, "empty")) == nil {
		paths = append(paths, "empty")
	}
	before := openDescriptors(t)
	for range 16 {
		for _, p := range paths {
			_ = WriteFile(filepath.Join(dir, p), []byte(targetPayload))
			_, _, _ = WrittenNames(filepath.Join(dir, p))
		}
	}
	if after := openDescriptors(t); after > before+4 {
		t.Errorf("open descriptors went from %d to %d over %d writes", before, after, 32*len(paths))
	}
}

// TestWriteFile_AnEmptyLinkNamesThePathOnce holds a link whose target is
// empty, which darwin makes, to a refusal that names the operand once.
func TestWriteFile_AnEmptyLinkNamesThePathOnce(t *testing.T) {
	t.Parallel()
	link := filepath.Join(t.TempDir(), "E.ys")
	if err := os.Symlink("", link); err != nil {
		t.Skipf("this host makes no empty link: %v", err)
	}
	err := WriteFile(link, []byte(targetPayload))
	if err == nil {
		t.Fatal("a write through an empty link reported success")
	}
	if n := strings.Count(err.Error(), link); n != 1 {
		t.Errorf("error %q names %s %d times, want once", err, link, n)
	}
}

// TestWriteFile_ASocketIsWrittenThrough holds a socket to a write through,
// like a FIFO: no rename can stand in for it.
func TestWriteFile_ASocketIsWrittenThrough(t *testing.T) {
	t.Parallel()
	dir, err := os.MkdirTemp("", "s") //nolint:usetesting // a socket's path must fit sun_path (104 bytes on darwin), and a t.TempDir path can be longer
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	sock := filepath.Join(dir, "sock")
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", sock)
	if err != nil {
		t.Skipf("unix sockets unavailable: %v", err)
	}
	defer l.Close()
	if _, ok := writtenThrough(sock); !ok {
		t.Error("a socket was judged a file to replace")
	}
}

// TestCheckOutput_AnotherProcessesStandardErrorPasses holds CheckOutput to this
// process's standard error: another process's /proc/<pid>/fd/2 is a file that
// process holds, which the write appends to.
func TestCheckOutput_AnotherProcessesStandardErrorPasses(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("only Linux names another process's descriptors by path")
	}
	path := fmt.Sprintf("/proc/%d/fd/2", os.Getppid())
	if err := CheckOutput(path, FormatJSON); err != nil {
		t.Errorf("CheckOutput(%s, json) = %v, want the path left to the write", path, err)
	}
}

// TestCheckRewrite_QuotesAStreamThatIsNotUTF8 holds the stream-rewrite
// refusal to the operand as [Open] names it: quoted when it is not valid
// UTF-8.
func TestCheckRewrite_QuotesAStreamThatIsNotUTF8(t *testing.T) {
	t.Parallel()
	fifo := filepath.Join(t.TempDir(), "f\xff.ys")
	if out, err := exec.CommandContext(t.Context(), "mkfifo", fifo).CombinedOutput(); err != nil {
		t.Skipf("mkfifo: %v: %s", err, out)
	}
	err := CheckRewrite(fifo, fifo)
	if err == nil {
		t.Fatal("a rewrite of a FIFO was not refused")
	}
	if text := err.Error(); !strings.Contains(text, strconv.Quote(fifo)) || strings.Contains(text, fifo) {
		t.Errorf("error %q must name %s quoted, never raw", text, strconv.Quote(fifo))
	}
}
