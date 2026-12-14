package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	lsp "github.com/simon-lentz/yammm/internal/lsp"
)

func frames(bodies ...string) string {
	var b strings.Builder
	for _, body := range bodies {
		fmt.Fprintf(&b, "Content-Length: %d\r\n\r\n%s", len(body), body)
	}
	return b.String()
}

const initializeBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":null,"rootUri":null,"capabilities":{}}}`

// serveBound is how long a server reading a file may run before its test fails.
const serveBound = 30 * time.Second

func serveFile(t *testing.T, input string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdin")
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	ctx, cancel := context.WithTimeout(t.Context(), serveBound)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], args...) //nolint:gosec // runs this test binary as the server
	cmd.Env = append(os.Environ(), serveEnv+"=1")
	var out, errOut bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, &out, &errOut
	err = cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatalf("the server ran past %v on input it reads to its end at once:\nstdout:\n%s\nstderr:\n%s", serveBound, out.String(), errOut.String())
	}
	if ee, ok := errors.AsType[*exec.ExitError](err); ok {
		return ee.ExitCode(), out.String(), errOut.String()
	}
	if err != nil {
		t.Fatal(err)
	}
	return 0, out.String(), errOut.String()
}

// A client may send shutdown and exit in one write, so exit arrives while shutdown's handler runs.
func TestRun_ShutdownAndExitInOneWriteExitZeroAfterTheReply(t *testing.T) {
	t.Parallel()
	input := frames(initializeBody, `{"jsonrpc":"2.0","method":"initialized","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"shutdown"}`, `{"jsonrpc":"2.0","method":"exit"}`)
	for run := range 20 {
		code, stdout, stderr := serveFile(t, input)
		if code != 0 {
			t.Fatalf("run %d exited %d, want 0:\n%s", run, code, stderr)
		}
		if !strings.Contains(stdout, `"id":2,"result":null`) {
			t.Fatalf("run %d wrote no reply to shutdown:\n%s", run, stdout)
		}
	}
}

func TestRun_ExitWithoutShutdownExitsOne(t *testing.T) {
	t.Parallel()
	code, _, stderr := serveFile(t, frames(initializeBody, `{"jsonrpc":"2.0","method":"exit"}`))
	if code != 1 {
		t.Errorf("exit without shutdown exited %d, want 1:\n%s", code, stderr)
	}
	if want := "yammm-lsp: " + lsp.ErrExitWithoutShutdown.Error() + "\n"; !strings.Contains(stderr, want) {
		t.Errorf("exit without shutdown wrote %q to stderr, want it to hold %q", stderr, want)
	}
}

// The length must not be allocated.
func TestRun_AContentLengthOutOfRangeEndsTheSessionAtExitOne(t *testing.T) {
	t.Parallel()
	for _, length := range []string{"9223372036854775807", "4611686018427387904", "2147483648", "-1", "12x"} {
		code, _, stderr := serveFile(t, "Content-Length: "+length+"\r\n\r\n{}")
		if code != 1 || !strings.Contains(stderr, "Content-Length") || strings.Contains(stderr, "panic") {
			t.Errorf("Content-Length %s exited %d, want 1 with an error naming the header:\n%s", length, code, stderr)
		}
	}
}

// A client's header that names a broken pipe is no disconnect.
func TestRun_AHeaderFaultExitsOneWhateverItsText(t *testing.T) {
	t.Parallel()
	for _, header := range []string{"broken pipe", "Content-Length: EPIPE", "Content-Length: broken pipe"} {
		code, _, stderr := serveFile(t, header+"\r\n\r\n{}")
		if code != 1 || strings.Contains(stderr, "panic") {
			t.Errorf("the header %q exited %d, want 1:\n%s", header, code, stderr)
		}
	}
}

// The server's writes block, and the end of input must still end the process within the bound.
func TestRun_AClientThatNeverReadsCannotHoldTheProcess(t *testing.T) {
	t.Parallel()
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer inR.Close()
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer outR.Close()
	defer outW.Close()

	cmd := exec.CommandContext(t.Context(), os.Args[0]) //nolint:gosec // runs this test binary as the server
	cmd.Env = append(os.Environ(), serveEnv+"=1")
	var stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = inR, outW, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	defer cmd.Process.Kill()

	// Each request draws an answer, and the answers outgrow every pipe's buffer.
	go func() {
		bodies := []string{initializeBody}
		for i := range 5000 {
			bodies = append(bodies, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"no/such/method"}`, i+2))
		}
		_, _ = inW.WriteString(frames(bodies...))
		_ = inW.Close()
	}()

	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatalf("the process outlived its input by 20 s:\n%s", stderr.String())
	}
}

// The server starts, and a document opened under the root is shown the loader's diagnostic. A root given
// explicitly is opened before any source is read, so it is refused though the document imports nothing.
func TestRun_ARefusedModuleRootIsADiagnosticOnEachDocument(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "regular")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	schema := filepath.Join(dir, "a.yammm")
	uri := "file://" + filepath.ToSlash(schema)
	if !strings.HasPrefix(filepath.ToSlash(schema), "/") {
		uri = "file:///" + filepath.ToSlash(schema)
	}
	open := fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"languageId":"yammm","version":1,"text":"schema \"a\"\n"}}}`, uri)
	for _, root := range []string{file, filepath.Join(dir, "\xff"), filepath.Join(dir, "missing")} {
		code, stdout, stderr := serveFile(t, frames(initializeBody, `{"jsonrpc":"2.0","method":"initialized","params":{}}`, open,
			`{"jsonrpc":"2.0","id":2,"method":"shutdown"}`, `{"jsonrpc":"2.0","method":"exit"}`), "--module-root", root)
		if code != 0 {
			t.Errorf("--module-root %q exited %d, want 0:\n%s", root, code, stderr)
		}
		if !strings.Contains(stdout, `"method":"textDocument/publishDiagnostics"`) || !strings.Contains(stdout, `"E_LOAD_IO_FAILURE"`) {
			t.Errorf("--module-root %q published no load diagnostic:\n%s", root, stdout)
		}
	}
}
