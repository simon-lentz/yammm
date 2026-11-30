package main

import (
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/cmd/yammm/internal/cli"
)

// TestRun_AJSONThatIsAFlagsValueAsksForText holds run() to the flags cobra
// read: a "--json" that cobra took as another flag's value asks for no
// document, so the command's text failure is written once and as text.
func TestRun_AJSONThatIsAFlagsValueAsksForText(t *testing.T) {
	for _, args := range [][]string{
		{"gen", "--to", "--json", "testdata/valid.yammm"},
		{"gen", "--to=--json", "testdata/valid.yammm"},
		{"gen", "-o", "--json", "--to", "nope", "testdata/valid.yammm"},
	} {
		code, _, stderr := runCLI(t, args...)
		if code != cli.ExitUsage {
			t.Errorf("%v: exit %d, want %d:\n%s", args, code, cli.ExitUsage, stderr)
		}
		if strings.Contains(stderr, "{") || strings.Count(stderr, "error:") != 1 {
			t.Errorf("%v: stderr must be the one text failure, no document:\n%s", args, stderr)
		}
	}
}
