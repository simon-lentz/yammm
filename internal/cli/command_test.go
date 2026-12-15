package cli

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestWithDiagnostics_ATrappedSignalFailsTheRun(t *testing.T) {
	t.Parallel()
	var stderr bytes.Buffer
	cmd := jsonCommand(&stderr)
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(&signalError{signal: os.Interrupt})
	cmd.SetContext(ctx)
	err := WithDiagnostics(func(*cobra.Command, []string, *DiagnosticSink) error { return nil })(cmd, nil)
	if code := ExitForError(err); code != ExitRuntime {
		t.Errorf("exit %d, want %d", code, ExitRuntime)
	}
	if !strings.Contains(stderr.String(), "interrupt signal received") {
		t.Errorf("the document does not state the signal:\n%s", stderr.String())
	}
}
