//go:build unix && !aix && !solaris

package cli_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
)

// stopSoon returns a copy of t's context that ends with cause "stopped" 100 ms later.
func stopSoon(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancelCause(t.Context())
	time.AfterFunc(100*time.Millisecond, func() { cancel(errors.New("stopped")) })
	return ctx
}

// returnsWithin returns call's value, and fails t when call has not returned after d.
func returnsWithin[T any](t *testing.T, d time.Duration, call func() T) T {
	t.Helper()
	done := make(chan T, 1)
	go func() { done <- call() }()
	var v T
	select {
	case v = <-done:
	case <-time.After(d):
		require.Fail(t, "the call did not return", "after %v", d)
	}
	return v
}

func TestWriteFile_AFIFOReceivesTheBytes(t *testing.T) {
	t.Parallel()
	fifo := filepath.Join(t.TempDir(), "pipe")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	received := make(chan string, 1)
	go func() {
		content, err := os.ReadFile(fifo)
		if err != nil {
			content = []byte(err.Error())
		}
		received <- string(content)
	}()
	require.NoError(t, cli.WriteFile(t.Context(), fifo, []byte(payload)))
	info, err := os.Lstat(fifo)
	require.NoError(t, err)
	require.NotZero(t, info.Mode()&fs.ModeNamedPipe, "the FIFO was replaced")
	assert.Equal(t, payload, returnsWithin(t, 10*time.Second, func() string { return <-received }))
}

// A FIFO's open for writing waits for a reader.
func TestWriteFile_TheContextsEndStopsTheWaitForAReader(t *testing.T) {
	t.Parallel()
	fifo := filepath.Join(t.TempDir(), "out.md")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	// A reader ends an open left waiting.
	t.Cleanup(func() {
		if r, err := os.OpenFile(fifo, os.O_RDONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = r.Close()
		}
	})
	ctx := stopSoon(t)
	err := returnsWithin(t, 10*time.Second, func() error { return cli.WriteFile(ctx, fifo, []byte(payload)) })
	stop, ok := errors.AsType[*diagnostic.ResultError](err)
	require.True(t, ok, "%v", err)
	assert.True(t, stop.Result.HasCode(diagnostic.E_CONTEXT_CANCELLED), "%v", err)
	require.ErrorContains(t, err, "write "+fifo+": stopped")
}

// rerun returns a command that runs this test alone in a child process, with env in its environment.
func rerun(t *testing.T, env string) *exec.Cmd {
	t.Helper()
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1") //nolint:gosec // runs this test binary again
	child.Env = append(os.Environ(), env)
	return child
}

// The write fails past the file size limit, which a child process sets so this test's own output is never cut
// by it.
func TestWriteFile_AFailedWriteLeavesNoStagingFile(t *testing.T) {
	const dirEnv = "YAMMM_CLI_FAILED_WRITE_DIR"
	if dir, ok := os.LookupEnv(dirEnv); ok {
		signal.Ignore(syscall.SIGXFSZ)
		var limit syscall.Rlimit
		require.NoError(t, syscall.Getrlimit(syscall.RLIMIT_FSIZE, &limit))
		lowered := limit
		lowered.Cur = 4
		require.NoError(t, syscall.Setrlimit(syscall.RLIMIT_FSIZE, &lowered))
		err := cli.WriteFile(t.Context(), filepath.Join(dir, "out.json"), []byte("0123456789"))
		// A binary built for coverage writes its counter files as it exits.
		require.NoError(t, syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit))
		require.ErrorIs(t, err, syscall.EFBIG)
		return
	}
	t.Parallel()
	dir := t.TempDir()
	out, err := rerun(t, dirEnv+"="+dir).CombinedOutput()
	require.NoError(t, err, "%s", out)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

// A shell opens `2>log` without O_APPEND, so output before and after the payload keeps its order only at the
// descriptor's own offset. A child process owns the redirected descriptor.
func TestWriteFile_StandardErrorContinuesItsStream(t *testing.T) {
	const childEnv = "YAMMM_CLI_STDERR_STREAM"
	if _, ok := os.LookupEnv(childEnv); ok {
		_, err := os.Stderr.WriteString("earlier\n")
		require.NoError(t, err)
		require.NoError(t, cli.WriteFile(t.Context(), "/dev/stderr", []byte(payload)))
		_, err = os.Stderr.WriteString("later\n")
		require.NoError(t, err)
		return
	}
	t.Parallel()
	log, err := os.Create(filepath.Join(t.TempDir(), "log"))
	require.NoError(t, err)
	defer log.Close()
	var out bytes.Buffer
	child := rerun(t, childEnv+"=1")
	child.Stdout, child.Stderr = &out, log
	require.NoError(t, child.Run(), "%s", &out)
	assert.Equal(t, "earlier\n"+payload+"later\n", readFile(t, log.Name()))
}

// Another process's descriptor, Linux's /proc/<pid>/fd/N, is not this process's to write at its offset.
func TestWriteFile_AnotherProcessesDescriptorIsAppendedTo(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("only Linux names another process's descriptors by path")
	}
	held, err := os.Create(filepath.Join(t.TempDir(), "held.txt"))
	require.NoError(t, err)
	defer held.Close()
	child := exec.CommandContext(t.Context(), "sh", "-c", "echo earlier >&3; echo ready; read -r line")
	child.ExtraFiles = []*os.File{held}
	stdin, err := child.StdinPipe()
	require.NoError(t, err)
	stdout, err := child.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, child.Start())
	line, err := bufio.NewReader(stdout).ReadString('\n')
	require.NoError(t, err)
	require.Equal(t, "ready\n", line)

	err = cli.WriteFile(t.Context(), fmt.Sprintf("/proc/%d/fd/3", child.Process.Pid), []byte(payload))

	_, stdinErr := stdin.Write([]byte("done\n"))
	require.NoError(t, stdinErr)
	require.NoError(t, child.Wait())
	require.NoError(t, err)
	assert.Equal(t, "earlier\n"+payload, readFile(t, held.Name()))
}

func openDescriptors(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/dev/fd")
	if err != nil {
		t.Skipf("/dev/fd cannot be read: %v", err)
	}
	return len(entries)
}

// The paths reach a file, a device, a chain of links, a link into a missing directory, a loop and, where the
// host makes one, an empty link. The test counts the process's descriptors, so it runs alone.
func TestWriteTarget_HoldsNoDescriptorAfterACall(t *testing.T) {
	dir := t.TempDir()
	plant(t, dir, map[string]fs.FileMode{"out.json": 0o600}, map[string]string{
		"null": os.DevNull, "chain": "chain2", "chain2": "x.ys", "absent": filepath.Join(dir, "absent", "x.ys"), "loop": "loop",
	})
	names := []string{"out.json", "null", "chain", "absent", "loop"}
	if os.Symlink("", filepath.Join(dir, "empty")) == nil {
		names = append(names, "empty")
	}
	for _, tc := range []struct {
		name string
		call func(path string)
	}{
		{"WriteFile", func(path string) { _ = cli.WriteFile(t.Context(), path, []byte(payload)) }},
		{"WrittenNames", func(path string) { _, _ = cli.WrittenNames(path) }},
		{"CheckOutput", func(path string) { _ = cli.CheckOutput(path, cli.FormatJSON) }},
		{"CheckRewrite", func(path string) { _ = cli.CheckRewrite(path, path) }},
	} {
		before := openDescriptors(t)
		for range 16 {
			for _, name := range names {
				tc.call(filepath.Join(dir, name))
			}
		}
		assert.LessOrEqual(t, openDescriptors(t), before+4, "%s left descriptors open", tc.name)
	}
}

// darwin makes a link whose target is empty.
func TestWriteFile_AnEmptyLinkNamesThePathOnce(t *testing.T) {
	t.Parallel()
	link := filepath.Join(t.TempDir(), "E.ys")
	if err := os.Symlink("", link); err != nil {
		t.Skipf("this host makes no empty link: %v", err)
	}
	err := cli.WriteFile(t.Context(), link, []byte(payload))
	require.Error(t, err)
	assert.Equal(t, 1, strings.Count(err.Error(), link), "%v", err)
}

// Text output, standard output, a FIFO named stderr, a path in directory form and another process's standard
// error all pass to the write.
func TestCheckOutput_RefusesStandardErrorUnderJSONAlone(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	fifo, link := filepath.Join(dir, "stderr"), filepath.Join(dir, "link")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	symlink(t, "/dev/stderr", link)

	long := t.TempDir()
	symlink(t, "/dev/fd", filepath.Join(long, "fdl"))
	for _, path := range []string{"/dev/stderr", "/dev/fd/2", link, longLink(t, long, "fdl/2")} {
		err := cli.CheckOutput(path, cli.FormatJSON)
		assert.Equal(t, cli.ExitUsage, cli.ExitForError(err), "%s: %v", path, err)
		require.NoError(t, cli.CheckOutput(path, cli.FormatText))
	}
	// go test can give standard output and standard error one pipe, and standard output passes either way.
	passed := []string{"/dev/stdout", fifo, "/dev/stderr/", "/dev/fd/2/.", link + "/"}
	if runtime.GOOS == "linux" {
		passed = append(passed, fmt.Sprintf("/proc/%d/fd/2", os.Getppid()))
	}
	for _, path := range passed {
		assert.NoError(t, cli.CheckOutput(path, cli.FormatJSON), path)
	}
}

// The refusal comes before any read: the operands after the output do not exist.
func TestCommands_RefuseToWriteToStandardErrorUnderJSON(t *testing.T) {
	t.Parallel()
	link := filepath.Join(t.TempDir(), "link")
	symlink(t, "/dev/stderr", link)
	for _, out := range []string{"/dev/stderr", "/dev/fd/2", link} {
		for _, args := range [][]string{
			{"gen", "--json", "--to", "md", "-o", out, "absent.yammm"},
			{"snapshot", "save", "--json", "-o", out, "absent.yammm", "absent.json"},
		} {
			r := clitest.Run(t, args...)
			assert.Equal(t, cli.ExitUsage, r.Code, "%q: %s", args, r.Stderr)
			assert.Empty(t, r.Stdout, "%q", args)
			issues := r.Issues(t)
			require.Len(t, issues, 1, "%q", args)
			assert.Contains(t, issues[0].Message, "standard error carries the diagnostics document", "%q", args)
		}
	}
}

// Many streams share a device such as a terminal, so descriptor 2 alone reaches standard error there. A child
// process has standard error on /dev/null.
func TestCheckOutput_RefusesOnlyTheDescriptorOfADevice(t *testing.T) {
	const childEnv = "YAMMM_CLI_STDERR_DEVICE"
	if _, ok := os.LookupEnv(childEnv); ok {
		assert.Equal(t, cli.ExitUsage, cli.ExitForError(cli.CheckOutput("/dev/stderr", cli.FormatJSON)))
		assert.NoError(t, cli.CheckOutput(os.DevNull, cli.FormatJSON))
		return
	}
	t.Parallel()
	var out bytes.Buffer
	child := rerun(t, childEnv+"=1")
	child.Stdout = &out // a nil Stderr is /dev/null
	require.NoError(t, child.Run(), "%s", &out)
}
