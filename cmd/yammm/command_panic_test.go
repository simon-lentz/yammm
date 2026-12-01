package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/simon-lentz/yammm/cmd/yammm/internal/cli"
	"github.com/simon-lentz/yammm/diag"
)

// TestWithDiagnostics_APanicIsAnInternalFailure holds a command that panics, a
// defect, to exit 3 with a Fatal E_INTERNAL issue: under --json inside the one
// document with the stack as its stack_trace detail, and in text with the
// stack printed after the message.
func TestWithDiagnostics_APanicIsAnInternalFailure(t *testing.T) {
	t.Parallel()
	for _, asJSON := range []bool{false, true} {
		root := newRootCmd("test")
		root.AddCommand(&cobra.Command{
			Use: "boom",
			RunE: withDiagnostics(func(*cobra.Command, []string, *cli.DiagnosticSink) error {
				panic("index out of range")
			}),
		})
		var stdout, stderr bytes.Buffer
		root.SetOut(&stdout)
		root.SetErr(&stderr)
		args := []string{"boom"}
		if asJSON {
			args = append(args, "--json")
		}
		root.SetArgs(args)
		panicked, err := executeRecovered(root)
		if panicked != nil {
			t.Fatalf("--json %v: the panic left the command: %v", asJSON, panicked)
		}
		if code := cli.ExitForError(err); code != cli.ExitRuntime {
			t.Errorf("--json %v: exit %d, want %d", asJSON, code, cli.ExitRuntime)
		}
		if !asJSON {
			text := stderr.String()
			if !strings.Contains(text, "E_INTERNAL") || !strings.Contains(text, "internal error: index out of range") || !strings.Contains(text, "goroutine ") {
				t.Errorf("text stderr must state the internal error and its stack:\n%s", text)
			}
			continue
		}
		doc := decodeDocument(t, stderr.String())
		if len(doc.Issues) != 1 {
			t.Fatalf("the document holds %d issues, want the one internal error:\n%s", len(doc.Issues), stderr.String())
		}
		iss := doc.Issues[0]
		stack, _ := iss.detail(diag.DetailKeyStackTrace)
		if iss.Code != diag.E_INTERNAL.String() || iss.Severity != "fatal" || !strings.Contains(iss.Message, "index out of range") || !strings.Contains(stack, "goroutine ") {
			t.Errorf("the issue is %+v, want a fatal E_INTERNAL naming the panic with its stack", iss)
		}
	}
}

// executeRecovered is [executeC] that reports a panic instead of raising it.
func executeRecovered(root *cobra.Command) (panicked any, err error) {
	defer func() { panicked = recover() }()
	_, err = executeC(root)
	return nil, err
}
