//go:build unix && !aix && !solaris

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
)

const (
	validSchema = "../../internal/cli/testdata/valid.yammm"
	uuidSchema  = "schema \"s\"\n\ntype T {\n\tid UUID primary\n}\n"
)

// mkfifo returns the path of a new FIFO.
func mkfifo(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fifo")
	require.NoError(t, syscall.Mkfifo(path, 0o600))
	return path
}

// withFIFO returns args with each "FIFO" replaced by path.
func withFIFO(path string, args []string) []string {
	args = slices.Clone(args)
	for i, arg := range args {
		if arg == "FIFO" {
			args[i] = path
		}
	}
	return args
}

// openWriter returns fifo's write end once a process holds its read end.
func openWriter(t *testing.T, fifo string) *os.File {
	t.Helper()
	for deadline := time.Now().Add(bound); ; time.Sleep(5 * time.Millisecond) {
		// A writer's non-blocking open fails with ENXIO until a reader holds the FIFO.
		w, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		if err == nil {
			t.Cleanup(func() { _ = w.Close() })
			return w
		}
		require.ErrorIs(t, err, syscall.ENXIO)
		require.True(t, time.Now().Before(deadline), "no process opened the FIFO")
	}
}

// assertStopped checks that cmd exited 3 and that its document holds the signal and the cancellation of what.
func assertStopped(t *testing.T, cmd *exec.Cmd, stderr *bytes.Buffer, sig syscall.Signal, what string) {
	t.Helper()
	assert.Equal(t, cli.ExitRuntime, cmd.ProcessState.ExitCode(), stderr)
	type failure struct{ Code, Message, Exit string }
	var got []failure
	for _, issue := range clitest.Issues(t, stderr.String()) {
		got = append(got, failure{issue.Code, issue.Message, issue.Detail("exit_code")})
	}
	received := sig.String() + " signal received"
	assert.ElementsMatch(t, []failure{
		{"E_CONTEXT_CANCELLED", what + ": " + received, ""},
		{"E_COMMAND_FAILED", received, "3"},
	}, got)
}

// assertKilled checks that sig ended the process whose Wait returned err.
func assertKilled(t *testing.T, err error, sig syscall.Signal) {
	t.Helper()
	ended, ok := errors.AsType[*exec.ExitError](err)
	require.True(t, ok, "%v", err)
	status, ok := ended.Sys().(syscall.WaitStatus)
	require.True(t, ok)
	assert.True(t, status.Signaled(), "%v", err)
	assert.Equal(t, sig, status.Signal())
}

// many returns the text of n items, each written by format, which takes the item's index.
func many(n int, before, format, sep, after string) string {
	items := make([]string, n)
	for i := range items {
		items[i] = fmt.Sprintf(format, i)
	}
	return before + strings.Join(items, sep) + after
}

// bigSchema writes a schema whose formatted or generated text fills any pipe's buffer.
func bigSchema(t *testing.T) string {
	t.Helper()
	return clitest.WriteFile(t, "big.yammm", many(3000, "schema \"big\"\n", "\ntype T%d {\n\tid String primary\n\tname String required\n}\n", "", ""))
}

// A run a signal stops while it waits to read an operand writes its document and exits 3.
func TestRun_ASignalStopsARunWaitingOnItsOperand(t *testing.T) {
	t.Parallel()
	schema := clitest.WriteFile(t, "s.yammm", uuidSchema)
	data := clitest.WriteFile(t, "d.json", `{"T": [{"id": "6ba7b810-9dad-11d1-80b4-00c04fd430c8"}]}`)
	out := filepath.Join(t.TempDir(), "out.ys")
	for _, args := range [][]string{
		{"fmt", "FIFO"},
		{"fmt", schema, "FIFO", schema},
		{"check", schema, "FIFO"},
		{"check", schema, data, "FIFO"},
		{"snapshot", "save", schema, data, "--into", "FIFO", "-o", out},
		{"snapshot", "verify", schema, "FIFO"},
		{"snapshot", "info", "FIFO"},
		{"snapshot", "info", "--header-only", "FIFO"},
	} {
		for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
			t.Run(strings.Join(args, " ")+"/"+sig.String(), func(t *testing.T) {
				t.Parallel()
				fifo := mkfifo(t)
				cmd := yammm(t, append([]string{"--json"}, withFIFO(fifo, args)...)...)
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				ended := start(t, cmd)
				openWriter(t, fifo)
				require.NoError(t, cmd.Process.Signal(sig))
				_ = wait(t, ended, 10*time.Second)
				assertStopped(t, cmd, &stderr, sig, "read "+fifo)
			})
		}
	}
}

// A text document states a stopped read, and the signal after it.
func TestRun_ATextDocumentStatesAStoppedRead(t *testing.T) {
	t.Parallel()
	schema := clitest.WriteFile(t, "s.yammm", uuidSchema)
	for _, args := range [][]string{{"fmt", "FIFO"}, {"fmt", schema, "FIFO", schema}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			fifo := mkfifo(t)
			cmd := yammm(t, withFIFO(fifo, args)...)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			ended := start(t, cmd)
			openWriter(t, fifo)
			require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
			_ = wait(t, ended, 10*time.Second)
			assert.Equal(t, cli.ExitRuntime, cmd.ProcessState.ExitCode())
			assert.Contains(t, stderr.String(), "[E_CONTEXT_CANCELLED]: read "+fifo+": terminated signal received")
			assert.Contains(t, stderr.String(), "error: terminated signal received")
		})
	}
}

// A run a signal stops while its write of standard output waits on a reader writes its document and exits 3.
func TestRun_ASignalStopsAWriteOfStandardOutput(t *testing.T) {
	t.Parallel()
	r, w := pipe(t)
	cmd := yammm(t, "--json", "fmt", bigSchema(t))
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = w, &stderr
	ended := start(t, cmd)
	require.NoError(t, w.Close()) // so a run that writes nothing ends the read
	// A byte read means the run is writing, so its signals are installed; nothing reads after it.
	_, err := r.Read(make([]byte, 1))
	require.NoError(t, err)
	require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
	_ = wait(t, ended, 10*time.Second)
	assertStopped(t, cmd, &stderr, syscall.SIGTERM, "write standard output")
}

// A run a signal stops while its write through a FIFO waits on the reader writes its document and exits 3.
func TestRun_ASignalStopsAWriteThroughAFIFO(t *testing.T) {
	t.Parallel()
	schema := clitest.WriteFile(t, "s.yammm", uuidSchema)
	data := clitest.WriteFile(t, "big.json", many(5000, `{"T": [`, `{"id": "00000000-0000-4000-8000-%012d"}`, ",", "]}"))
	for _, args := range [][]string{
		{"gen", "--to", "md", "-o", "FIFO", bigSchema(t)},
		{"snapshot", "save", schema, data, "-o", "FIFO"},
	} {
		t.Run(args[0], func(t *testing.T) {
			t.Parallel()
			fifo := mkfifo(t)
			// A non-blocking open of the read end returns before a writer comes.
			r, err := os.OpenFile(fifo, os.O_RDONLY|syscall.O_NONBLOCK, 0)
			require.NoError(t, err)
			defer r.Close()
			cmd := yammm(t, append([]string{"--json"}, withFIFO(fifo, args)...)...)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			ended := start(t, cmd)
			// A byte read means the run is writing, so its signals are installed; nothing reads after it.
			require.Eventually(t, func() bool {
				n, _ := r.Read(make([]byte, 1))
				return n == 1
			}, bound, 5*time.Millisecond, "the run wrote nothing")
			require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
			_ = wait(t, ended, 10*time.Second)
			assertStopped(t, cmd, &stderr, syscall.SIGTERM, "write "+fifo)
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
		require.NoError(t, os.WriteFile(path, []byte("schema \"e\"\n\ntype {\n"), 0o600))
		args = append(args, path)
	}
	r, w := pipe(t)
	cmd := yammm(t, args...)
	cmd.Stderr = w
	ended := start(t, cmd)
	require.NoError(t, w.Close()) // so a run that writes nothing ends the read
	// A byte read means the run is flushing, so its signals are installed; nothing reads after it.
	_, err := r.Read(make([]byte, 1))
	require.NoError(t, err)
	time.Sleep(200 * time.Millisecond)
	require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
	_ = wait(t, ended, 10*time.Second)
	assert.Equal(t, cli.ExitRuntime, cmd.ProcessState.ExitCode())
}

// The signals are released before the document is written, so a signal then takes its default action.
func TestRun_ASignalWhileTheDocumentIsWrittenEndsTheRunAtOnce(t *testing.T) {
	t.Parallel()
	data := clitest.WriteFile(t, "d.json", many(5000, `{"Person": [`, `{"id": "p%d"}`, ",", "]}"))
	r, w := pipe(t)
	cmd := yammm(t, "--json", "check", validSchema, data)
	cmd.Stderr = w
	ended := start(t, cmd)
	require.NoError(t, w.Close()) // so a run that writes nothing ends the read
	// A byte read means the document is being written. Nothing reads after it, so the write blocks.
	_, err := r.Read(make([]byte, 1))
	require.NoError(t, err)
	require.NoError(t, cmd.Process.Signal(syscall.SIGINT))
	assertKilled(t, wait(t, ended, 3*time.Second), syscall.SIGINT)
}

// help, --version and a completion script take a signal's default action.
func TestRun_ASignalEndsCobrasOwnOutput(t *testing.T) {
	t.Parallel()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	require.NoError(t, err)
	w, r := os.NewFile(uintptr(fds[0]), "w"), os.NewFile(uintptr(fds[1]), "r")
	defer r.Close()
	defer w.Close()
	for _, fd := range fds {
		syscall.CloseOnExec(fd) // so no other test's process holds an end open
		for _, opt := range []int{syscall.SO_SNDBUF, syscall.SO_RCVBUF} {
			require.NoError(t, syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, opt, 1024))
		}
	}
	cmd := yammm(t, "completion", "bash")
	cmd.Stdout = w
	ended := start(t, cmd)
	require.NoError(t, w.Close()) // so a run that writes nothing ends the read
	// A byte read means the script is being written. Nothing reads after it, so the write blocks.
	_, err = r.Read(make([]byte, 1))
	require.NoError(t, err)
	require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
	assertKilled(t, wait(t, ended, 3*time.Second), syscall.SIGTERM)
}

// SIGINT the process starts with ignored stays ignored.
func TestRun_AnIgnoredInterruptStaysIgnored(t *testing.T) {
	t.Parallel()
	path, err := exec.LookPath("yammm")
	require.NoError(t, err)
	fifo := mkfifo(t)
	cmd := exec.CommandContext(t.Context(), "sh", "-c", `trap "" INT; exec "$0" "$@"`, path, "--json", "fmt", fifo)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	ended := start(t, cmd)
	// The exec'd process holds the FIFO, after the shell set the disposition.
	w := openWriter(t, fifo)
	require.NoError(t, cmd.Process.Signal(syscall.SIGINT))
	_, err = w.WriteString(uuidSchema)
	require.NoError(t, err)
	require.NoError(t, w.Close())
	require.NoError(t, wait(t, ended, bound), stderr.String())
}

// A closed pipe fails the write of standard output, and the run reports it, where SIGPIPE would end the process.
func TestRun_AClosedStandardOutputExitsRuntimeWithTheDocument(t *testing.T) {
	t.Parallel()
	const message = "write standard output: broken pipe"
	for _, args := range [][]string{
		{"gen", "--to", "md", validSchema},
		{"--json", "gen", "--to", "md", validSchema},
		{"--json", "--help"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			r, w := pipe(t)
			require.NoError(t, r.Close())
			cmd := yammm(t, args...)
			var stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = w, &stderr
			_ = wait(t, start(t, cmd), bound)
			assert.Equal(t, cli.ExitRuntime, cmd.ProcessState.ExitCode())
			if args[0] != "--json" {
				assert.Equal(t, "error: "+message+"\n", stderr.String())
				return
			}
			want := []clitest.Issue{{Severity: "error", Code: "E_COMMAND_FAILED", Message: message, Details: []clitest.Detail{{Key: "exit_code", Value: "3"}}}}
			assert.Empty(t, cmp.Diff(want, clitest.Issues(t, stderr.String())))
		})
	}
}

// genMD returns a run of "gen --to md" under --json that writes its payload to out.
func genMD(t *testing.T, out string) *exec.Cmd {
	t.Helper()
	return yammm(t, "gen", "--json", "--to", "md", "-o", out, validSchema)
}

// assertOutputRefused checks that cmd exited 2 and that the document is the refusal of out alone.
func assertOutputRefused(t *testing.T, cmd *exec.Cmd, stderr, out string) {
	t.Helper()
	assert.Equal(t, cli.ExitUsage, cmd.ProcessState.ExitCode(), stderr)
	issues := clitest.Issues(t, stderr)
	require.Len(t, issues, 1)
	assert.Equal(t, fmt.Sprintf("invalid --output %q: under --json standard error carries the diagnostics document; write the payload to another file", out), issues[0].Message)
}

// stream returns a new file that stands for a process's stream, and a function that reads it.
func stream(t *testing.T) (*os.File, func() string) {
	t.Helper()
	path := clitest.WriteFile(t, "stream", "")
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.Close() })
	return f, func() string {
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		return string(data)
	}
}

// A pipe that standard error holds is refused through another descriptor too.
func TestOutput_StandardErrorsPipeIsRefusedUnderJSON(t *testing.T) {
	t.Parallel()
	r, w := pipe(t)
	cmd := genMD(t, "/dev/fd/3")
	cmd.Stderr = w
	cmd.ExtraFiles = []*os.File{w}
	// The document fits the pipe's buffer, so the process ends before it is read.
	_ = wait(t, start(t, cmd), bound)
	require.NoError(t, w.Close())
	stderr, err := io.ReadAll(r)
	require.NoError(t, err)
	assertOutputRefused(t, cmd, string(stderr), "/dev/fd/3")
}

// Standard error's file is refused by any name that reaches it, a hard link included.
func TestOutput_StandardErrorsFileIsRefusedUnderJSON(t *testing.T) {
	t.Parallel()
	for name, route := range map[string]func(t *testing.T, file string) string{
		"its name": func(_ *testing.T, file string) string { return file },
		"a hard link": func(t *testing.T, file string) string {
			t.Helper()
			link := filepath.Join(t.TempDir(), "link.md")
			require.NoError(t, os.Link(file, link))
			return link
		},
		"a descriptor": func(*testing.T, string) string { return "/dev/fd/3" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			stderr, read := stream(t)
			out := route(t, stderr.Name())
			cmd := genMD(t, out)
			cmd.Stderr = stderr
			cmd.ExtraFiles = []*os.File{stderr}
			_ = wait(t, start(t, cmd), bound)
			assertOutputRefused(t, cmd, read(), out)
		})
	}
}

// When standard output and standard error share a file, a payload written through standard output lands before
// the document, as without --output.
func TestOutput_StandardOutputSharedWithStandardErrorIsWrittenThrough(t *testing.T) {
	t.Parallel()
	payload, err := yammm(t, "gen", "--to", "md", validSchema).Output()
	require.NoError(t, err)
	for _, out := range []string{"/dev/stdout", "/dev/fd/1"} {
		streams, read := stream(t)
		cmd := genMD(t, out)
		cmd.Stdout, cmd.Stderr = streams, streams
		require.NoError(t, wait(t, start(t, cmd), bound), read())
		assert.Equal(t, string(payload)+"{\"issues\":[]}\n", read(), out)
	}
}

// Descriptor 3 has its own offset, so the document would overwrite a payload written through it.
func TestOutput_TheSharedFileIsRefusedByAnyOtherRoute(t *testing.T) {
	t.Parallel()
	for _, route := range []string{"/dev/stderr", "/dev/fd/2", "/dev/fd/3", "name"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			streams, read := stream(t)
			out := route
			if route == "name" {
				out = streams.Name()
			}
			own, err := os.OpenFile(streams.Name(), os.O_WRONLY, 0)
			require.NoError(t, err)
			defer own.Close()
			cmd := genMD(t, out)
			cmd.Stdout, cmd.Stderr = streams, streams
			cmd.ExtraFiles = []*os.File{own}
			_ = wait(t, start(t, cmd), bound)
			assertOutputRefused(t, cmd, read(), out)
		})
	}
}

// A terminal or /dev/null is shared by design: only descriptor 2 reaches standard error there.
func TestOutput_ACharacterDeviceIsNotStandardErrorsFile(t *testing.T) {
	t.Parallel()
	// A nil Stderr is the null device.
	require.NoError(t, genMD(t, "/dev/null").Run())
}

// A client that stops reading fills the output pipe, and the session gate's write of its refusals then
// blocks. A signal must still end the process at the bound.
func TestLSP_ASignalEndsAServerBlockedOnItsOutput(t *testing.T) {
	t.Parallel()
	inR, inW := pipe(t)
	outR, outW := pipe(t)
	cmd := yammm(t, "lsp")
	var stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = inR, outW, &stderr
	ended := start(t, cmd)

	// The writer stops when the server stops reading, so it runs apart from the test.
	go func() {
		for i := range 100000 {
			if _, err := inW.WriteString(frames(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"no/such/method"}`, i))); err != nil {
				return
			}
		}
	}()
	// A byte read means the server answers. Nothing reads after it, and the sleep lets the pipe fill.
	require.NoError(t, outR.SetReadDeadline(time.Now().Add(bound)))
	_, err := outR.Read(make([]byte, 1))
	require.NoError(t, err)
	time.Sleep(time.Second)

	signalled := time.Now()
	require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
	require.NoError(t, wait(t, ended, 20*time.Second), &stderr)
	assert.GreaterOrEqual(t, time.Since(signalled), 5*time.Second, "the handlers get the whole bound")
}

// A blocking stdin's read outlives every call, and the process must not wait for it.
func TestLSP_ASignalEndsABlockingReadAtOnce(t *testing.T) {
	t.Parallel()
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			t.Parallel()
			inR, inW := pipe(t)
			outR, outW := pipe(t)
			cmd := yammm(t, "lsp")
			var stderr bytes.Buffer
			cmd.Stdin, cmd.Stdout, cmd.Stderr = inR, outW, &stderr
			ended := start(t, cmd)

			// A response proves the server's read is running.
			_, err := inW.WriteString(frames(`{"jsonrpc":"2.0","id":1,"method":"no/such/method"}`))
			require.NoError(t, err)
			require.NoError(t, outR.SetReadDeadline(time.Now().Add(bound)))
			_, err = outR.Read(make([]byte, 1))
			require.NoError(t, err)

			signalled := time.Now()
			require.NoError(t, cmd.Process.Signal(sig))
			require.NoError(t, wait(t, ended, bound), &stderr)
			assert.Less(t, time.Since(signalled), 5*time.Second)
		})
	}
}
