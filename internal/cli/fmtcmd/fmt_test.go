package fmtcmd

import (
	"fmt"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/format"
)

func TestFormatFailure_RefusalIsTheFormattersFault(t *testing.T) {
	t.Parallel()

	refusal := formatFailure("a.yammm", fmt.Errorf("%w: token 3", format.ErrNotPreserved))
	if code := cli.ExitForError(refusal); code != cli.ExitRuntime {
		t.Errorf("refusal exit = %d, want %d", code, cli.ExitRuntime)
	}
	if msg := refusal.Error(); !strings.HasPrefix(msg, "a.yammm: ") || !strings.Contains(msg, "left unchanged") {
		t.Errorf("refusal message = %q, want the path and that the file is left unchanged", msg)
	}

	_, parseErr := format.Source([]byte("schema \"s\"\ntype T {\n"))
	if parseErr == nil {
		t.Fatal("the unparseable input parsed")
	}
	if code := cli.ExitForError(formatFailure("b.yammm", parseErr)); code != cli.ExitValidation {
		t.Errorf("parse failure exit = %d, want %d", code, cli.ExitValidation)
	}
}
