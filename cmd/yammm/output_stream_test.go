package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/cli"
)

// fileStream returns a new file to stand for a process stream, and a function that reads what it holds.
func fileStream(t *testing.T) (*os.File, func() string) {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "stream"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f, func() string {
		data, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
}

// A pipe that standard error holds is refused through another descriptor too.
func TestOutput_StandardErrorsPipeIsRefusedUnderJSON(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("off Unix only the name is judged")
	}
	t.Parallel()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	cmd := exec.CommandContext(t.Context(), "yammm", "gen", "--json", "--to", "md", "-o", "/dev/fd/3", "testdata/valid.yammm")
	cmd.Stderr = w
	cmd.ExtraFiles = []*os.File{w}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	stderr, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); cmd.ProcessState.ExitCode() != cli.ExitUsage {
		t.Fatalf("%v, want exit %d:\n%s", err, cli.ExitUsage, stderr)
	}
	if doc := decodeDocument(t, string(stderr)); len(doc.Issues) != 1 {
		t.Errorf("the document must hold the one refusal: %+v", doc.Issues)
	}
}

// Standard error's file is refused by any name that reaches it, a hard link included.
func TestOutput_StandardErrorsFileIsRefusedUnderJSON(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("off Unix only the name is judged")
	}
	t.Parallel()
	for _, route := range []string{"name", "hard link", "descriptor"} {
		stderr, read := fileStream(t)
		out := stderr.Name()
		switch route {
		case "hard link":
			out = filepath.Join(t.TempDir(), "link.md")
			if err := os.Link(stderr.Name(), out); err != nil {
				t.Fatal(err)
			}
		case "descriptor":
			out = "/dev/fd/3"
		}
		// In process a test swaps os.Stderr alone, so descriptor 2 needs a process of its own.
		cmd := exec.CommandContext(t.Context(), "yammm", "gen", "--json", "--to", "md", "-o", out, "testdata/valid.yammm")
		cmd.Stderr = stderr
		cmd.ExtraFiles = []*os.File{stderr}
		if err := cmd.Run(); cmd.ProcessState.ExitCode() != cli.ExitUsage {
			t.Errorf("-o %s: %v, want exit %d:\n%s", out, err, cli.ExitUsage, read())
			continue
		}
		doc := decodeDocument(t, read())
		if len(doc.Issues) != 1 || !strings.Contains(doc.Issues[0].Message, "standard error carries the diagnostics document") {
			t.Errorf("-o %s: the document must hold the one refusal: %+v", out, doc.Issues)
		}
	}
}

// When standard output and standard error share a file, a payload written through standard output lands before
// the document, as without --output. Any other descriptor or name of the file is refused: descriptor 3 has its
// own offset, so the document would overwrite the payload.
func TestOutput_StandardOutputSharedWithStandardErrorIsWrittenThrough(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("off Unix only the name is judged")
	}
	t.Parallel()
	payload, err := exec.CommandContext(t.Context(), "yammm", "gen", "--to", "md", "testdata/valid.yammm").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, out := range []string{"/dev/stdout", "/dev/fd/1"} {
		streams, read := fileStream(t)
		cmd := exec.CommandContext(t.Context(), "yammm", "gen", "--json", "--to", "md", "-o", out, "testdata/valid.yammm")
		cmd.Stdout, cmd.Stderr = streams, streams
		if err := cmd.Run(); err != nil {
			t.Errorf("-o %s: %v, want exit 0:\n%s", out, err, read())
			continue
		}
		if got, want := read(), string(payload)+"{\"issues\":[]}\n"; got != want {
			t.Errorf("-o %s: the shared file holds\n%q\nwant the payload, then the document\n%q", out, got, want)
		}
	}
	for _, route := range []string{"/dev/stderr", "/dev/fd/2", "/dev/fd/3", "name"} {
		streams, read := fileStream(t)
		out := route
		if route == "name" {
			out = streams.Name()
		}
		own, err := os.OpenFile(streams.Name(), os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = own.Close() })
		cmd := exec.CommandContext(t.Context(), "yammm", "gen", "--json", "--to", "md", "-o", out, "testdata/valid.yammm")
		cmd.Stdout, cmd.Stderr = streams, streams
		cmd.ExtraFiles = []*os.File{own}
		if err := cmd.Run(); cmd.ProcessState.ExitCode() != cli.ExitUsage {
			t.Errorf("-o %s: %v, want exit %d:\n%s", route, err, cli.ExitUsage, read())
			continue
		}
		doc := decodeDocument(t, read())
		if len(doc.Issues) != 1 || !strings.Contains(doc.Issues[0].Message, "standard error carries the diagnostics document") {
			t.Errorf("-o %s: the document must hold the one refusal: %+v", route, doc.Issues)
		}
	}
}

// A terminal or /dev/null is shared by design: only descriptor 2 reaches standard error there.
func TestOutput_ACharacterDeviceIsNotStandardErrorsFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no /dev/null")
	}
	t.Parallel()
	// A nil Stderr is the null device.
	cmd := exec.CommandContext(t.Context(), "yammm", "gen", "--json", "--to", "md", "-o", "/dev/null", "testdata/valid.yammm")
	if err := cmd.Run(); err != nil {
		t.Errorf("-o /dev/null with standard error on /dev/null: %v, want exit 0", err)
	}
}

// Under --json standard error carries only the diagnostics document. Text output still writes there.
func TestOutput_StandardErrorIsRefusedUnderJSON(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no /dev/stderr")
	}
	link := filepath.Join(t.TempDir(), "err")
	symlinkOrSkip(t, "/dev/stderr", link)
	for _, out := range []string{"/dev/stderr", "/dev/fd/2", link} {
		for _, args := range [][]string{
			{"gen", "--json", "--to", "md", "-o", out, "testdata/valid.yammm"},
			{"snapshot", "save", "--json", "-o", out, "testdata/valid.yammm", "testdata/data.json"},
		} {
			code, _, stderr := runCLI(t, args...)
			if code != cli.ExitUsage {
				t.Errorf("%v: exit %d, want %d:\n%s", args, code, cli.ExitUsage, stderr)
				continue
			}
			doc := decodeDocument(t, stderr)
			if len(doc.Issues) != 1 || !strings.Contains(doc.Issues[0].Message, "standard error carries the diagnostics document") {
				t.Errorf("%v: the document must hold the one refusal: %+v", args, doc.Issues)
			}
		}
	}
}
