package cli

import (
	"bytes"
	"strings"
	"syscall"
	"testing"

	"github.com/spf13/cobra"
)

// It signals its own process, so it runs alone.
func TestWithDiagnostics_ASignalFailsTheRunWithExitCode3(t *testing.T) {
	var stderr bytes.Buffer
	cmd := jsonCommand(&stderr)
	err := WithDiagnostics(func(cmd *cobra.Command, _ []string, _ *DiagnosticSink) error {
		signalSelf(t, syscall.SIGTERM)
		<-cmd.Context().Done()
		return nil
	})(cmd, nil)
	if code := ExitForError(err); code != ExitRuntime {
		t.Errorf("exit %d, want %d", code, ExitRuntime)
	}
	doc := stderr.String()
	if !strings.Contains(doc, "terminated signal received") || !strings.Contains(doc, `{"key":"exit_code","value":"3"}`) {
		t.Errorf("the document does not state the signal with exit code 3:\n%s", doc)
	}
}
