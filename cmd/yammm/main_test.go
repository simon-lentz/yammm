package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/rogpeppe/go-internal/testscript"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
	"github.com/simon-lentz/yammm/internal/lsp"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// TestMain registers main as the `yammm` command and puts it on PATH, so a script or a test that runs it
// re-executes this test binary and captures what the shipped binary writes.
func TestMain(m *testing.M) {
	testscript.Main(m, map[string]func(){
		"yammm": main,
	})
}

// testscript can assert only pass or fail, so the in-process tests own the exact exit codes.
func TestScripts(t *testing.T) {
	t.Parallel()
	testscript.Run(t, testscript.Params{
		Dir:           "testdata/script",
		UpdateScripts: yammmtest.Update(),
	})
}

// bound is how long a process that should end may run before its test fails.
const bound = 30 * time.Second

func yammm(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	return exec.CommandContext(t.Context(), "yammm", args...)
}

// start starts cmd, which the end of the test kills, and returns the channel its Wait reports on.
func start(t *testing.T, cmd *exec.Cmd) <-chan error {
	t.Helper()
	require.NoError(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	return ended
}

// wait returns what ended reports, and fails the test when the process outlives limit.
func wait(t *testing.T, ended <-chan error, limit time.Duration) error {
	t.Helper()
	select {
	case err := <-ended:
		return err
	case <-time.After(limit):
		require.FailNow(t, "the process outlived its limit", limit)
		return nil
	}
}

// pipe returns the ends of a new pipe, which the end of the test closes.
func pipe(t *testing.T) (r, w *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = r.Close()
		_ = w.Close()
	})
	return r, w
}

// A command writes to the streams it is given and never to the process's own, which an in-process run cannot see.
func TestMain_WritesWhatRunWrites(t *testing.T) {
	t.Parallel()
	const testdata = "../../internal/cli/testdata/"
	const schema, data, stored = testdata + "valid.yammm", testdata + "data.json", testdata + "valid_snapshot.ys"
	for _, args := range [][]string{
		{"validate", schema},
		{"check", schema, data},
		{"fmt", schema},
		{"fmt", "-l", "-w", clitest.CopyFile(t, schema)},
		{"gen", "--to", "go", schema},
		{"gen", "--to", "md", schema},
		{"gen", "--to", "cypher", schema},
		{"neo4j", "diff", "--uri", "bolt://127.0.0.1:1", schema},
		{"snapshot", "save", "-o", filepath.Join(t.TempDir(), "made.ys"), schema, data},
		{"snapshot", "save", "--into", stored, "-o", filepath.Join(t.TempDir(), "merged.ys"), schema, testdata + "data_carol.json"},
		{"snapshot", "info", stored},
		{"snapshot", "info", "--header-only", stored},
		{"snapshot", "info", "--dir", testdata},
		{"snapshot", "verify", "--revalidate", schema, stored},
		{"snapshot", "update-metadata", "-s", "a=b", clitest.CopyFile(t, stored)},
	} {
		t.Run(strings.Join(args[:2], " "), func(t *testing.T) {
			t.Parallel()
			for _, line := range [][]string{args, append([]string{"--json"}, args...)} {
				want := clitest.Run(t, line...)
				var stdout, stderr bytes.Buffer
				cmd := yammm(t, line...)
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				_ = wait(t, start(t, cmd), bound)
				got := clitest.Result{Code: cmd.ProcessState.ExitCode(), Stdout: stdout.String(), Stderr: stderr.String()}
				assert.Empty(t, cmp.Diff(want, got), "%q", line)
			}
		})
	}
}

func frames(bodies ...string) string {
	var b strings.Builder
	for _, body := range bodies {
		fmt.Fprintf(&b, "Content-Length: %d\r\n\r\n%s", len(body), body)
	}
	return b.String()
}

const (
	initialize  = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":null,"rootUri":null,"capabilities":{}}}`
	initialized = `{"jsonrpc":"2.0","method":"initialized","params":{}}`
	shutdown    = `{"jsonrpc":"2.0","id":2,"method":"shutdown"}`
	exit        = `{"jsonrpc":"2.0","method":"exit"}`
)

// serve runs the language server on a standard input that holds input and then ends.
func serve(t *testing.T, input string, args ...string) clitest.Result {
	t.Helper()
	in, err := os.Open(clitest.WriteFile(t, "stdin", input))
	require.NoError(t, err)
	defer in.Close()
	cmd := yammm(t, append([]string{"lsp"}, args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, &stdout, &stderr
	_ = wait(t, start(t, cmd), bound)
	return clitest.Result{Code: cmd.ProcessState.ExitCode(), Stdout: stdout.String(), Stderr: stderr.String()}
}

// The flags an editor passes are accepted, and the client is told the program's version.
func TestLSP_ServesWithEveryFlag(t *testing.T) {
	t.Parallel()
	log := filepath.Join(t.TempDir(), "server.log")
	r := serve(t, frames(initialize, shutdown, exit),
		"--stdio", "--debounce-delay", "5ms", "--log-level", "debug", "--log-file", log, "--module-root", t.TempDir(), "--no-color")
	assert.Equal(t, cli.ExitOK, r.Code)
	assert.Empty(t, r.Stderr)
	assert.Contains(t, r.Stdout, fmt.Sprintf(`"serverInfo":{"name":"yammm","version":%q}`, resolveVersion(version)))
	data, err := os.ReadFile(log)
	require.NoError(t, err)
	assert.Contains(t, string(data), `"debounce_delay":5000000`)
}

// A client may send shutdown and exit in one write, so exit arrives while shutdown's handler runs.
func TestLSP_ShutdownAndExitInOneWriteExitZeroAfterTheReply(t *testing.T) {
	t.Parallel()
	for range 20 {
		r := serve(t, frames(initialize, initialized, shutdown, exit))
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		require.Contains(t, r.Stdout, `"id":2,"result":null`)
	}
}

func TestLSP_ExitWithoutShutdownExitsOne(t *testing.T) {
	t.Parallel()
	r := serve(t, frames(initialize, exit))
	assert.Equal(t, 1, r.Code)
	assert.Contains(t, r.Stderr, "error: "+lsp.ErrExitWithoutShutdown.Error()+"\n")
}

// A length is not allocated before it is judged, and a header that names a broken pipe is no disconnect.
func TestLSP_AHeaderFaultExitsRuntime(t *testing.T) {
	t.Parallel()
	for header, want := range map[string]string{
		"Content-Length: 9223372036854775807": "Content-Length",
		"Content-Length: 4611686018427387904": "Content-Length",
		"Content-Length: 2147483648":          "Content-Length",
		"Content-Length: -1":                  "Content-Length",
		"Content-Length: 12x":                 "Content-Length",
		"Content-Length: EPIPE":               "Content-Length",
		"Content-Length: broken pipe":         "Content-Length",
		"broken pipe":                         "broken pipe",
	} {
		t.Run(header, func(t *testing.T) {
			t.Parallel()
			r := serve(t, header+"\r\n\r\n{}")
			assert.Equal(t, cli.ExitRuntime, r.Code)
			assert.Contains(t, r.Stderr, want)
			assert.NotContains(t, r.Stderr, "panic")
		})
	}
}

// The input stays open, so only the failed write of the reply can end the session.
func TestLSP_AClientThatStopsTakingOutputEndsTheSession(t *testing.T) {
	t.Parallel()
	inR, inW := pipe(t)
	outR, outW := pipe(t)
	require.NoError(t, outR.Close())
	_, err := io.WriteString(inW, frames(initialize))
	require.NoError(t, err)
	cmd := yammm(t, "lsp")
	var stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = inR, outW, &stderr
	require.NoError(t, wait(t, start(t, cmd), bound), stderr.String())
}

// The server's writes block, and the end of input must still end the process.
func TestLSP_AClientThatNeverReadsCannotHoldTheProcess(t *testing.T) {
	t.Parallel()
	inR, inW := pipe(t)
	_, outW := pipe(t)
	cmd := yammm(t, "lsp")
	cmd.Stdin, cmd.Stdout = inR, outW
	ended := start(t, cmd)

	// Each request draws an answer, and the answers outgrow every pipe's buffer.
	go func() {
		bodies := []string{initialize}
		for i := range 5000 {
			bodies = append(bodies, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"no/such/method"}`, i+2))
		}
		_, _ = inW.WriteString(frames(bodies...))
		_ = inW.Close()
	}()
	_ = wait(t, ended, 20*time.Second)
}

// The server starts, and a document opened under the root is shown the loader's diagnostic. A root given
// explicitly is opened before any source is read, so it is refused though the document imports nothing.
func TestLSP_ARefusedModuleRootIsADiagnosticOnEachDocument(t *testing.T) {
	t.Parallel()
	file := clitest.WriteFile(t, "regular", "")
	dir := filepath.Dir(file)
	schema := filepath.ToSlash(filepath.Join(dir, "a.yammm"))
	uri := "file:///" + strings.TrimPrefix(schema, "/")
	open := fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"languageId":"yammm","version":1,"text":"schema \"a\"\n"}}}`, uri)
	for name, root := range map[string]string{
		"a file":        file,
		"not UTF-8":     filepath.Join(dir, "\xff"),
		"a missing one": filepath.Join(dir, "missing"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := serve(t, frames(initialize, initialized, open, shutdown, exit), "--module-root", root)
			assert.Equal(t, cli.ExitOK, r.Code, r.Stderr)
			assert.Contains(t, r.Stdout, `"method":"textDocument/publishDiagnostics"`)
			assert.Contains(t, r.Stdout, `"E_LOAD_IO_FAILURE"`)
		})
	}
}
