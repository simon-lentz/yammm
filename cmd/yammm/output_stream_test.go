package main

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/cmd/yammm/internal/cli"
)

// TestOutput_StandardErrorIsRefusedUnderJSON holds --output to the rule that
// standard error carries only the diagnostics document under --json: a path
// naming fd 2, by any spelling, is refused at exit 2 before any payload is
// written, and text output still writes there.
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
