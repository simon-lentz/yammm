package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/cmd/yammm/internal/cli"
)

// W_ANNOTATION_SHADOWED is the only guard against a subtype that drops an inherited @writeOnce. These are the
// commands a schema path alone can drive.
func TestLoadWarningsRenderedByEveryCommand(t *testing.T) {
	t.Parallel()

	const fixture = "testdata/annotation_shadowed.yammm"
	tests := []struct {
		name string
		args []string
	}{
		{"validate", []string{"validate", fixture}},
		{"gen --to cypher", []string{"gen", "--to", "cypher", fixture}},
		{"gen md", []string{"gen", "--to", "md", fixture}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			code, stderr := executeCmdStderr(t, tt.args...)
			if code != cli.ExitOK {
				t.Errorf("exit code = %d, want %d: a warnings-only load must not fail the command", code, cli.ExitOK)
			}
			if !strings.Contains(stderr, "W_ANNOTATION_SHADOWED") {
				t.Errorf("the shadowed-annotation warning must reach stderr; got:\n%s", stderr)
			}
		})
	}
}

// A load warning and a later phase's diagnostics must not be two documents.
func TestJSONDiagnosticsAreOneDocumentPerInvocation(t *testing.T) {
	t.Parallel()

	const (
		schemaPath = "testdata/annotation_shadowed.yammm"
		dataPath   = "testdata/annotation_shadowed_bad.json"
	)
	tests := []struct {
		name string
		args []string
	}{
		{"check", []string{"check", "--json", schemaPath, dataPath}},
		{"snapshot save", []string{"snapshot", "save", "--json", "-o", filepath.Join(t.TempDir(), "out.ys"), schemaPath, dataPath}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, stderr := executeCmdStderr(t, tt.args...)

			dec := json.NewDecoder(strings.NewReader(stderr))
			var doc json.RawMessage
			if err := dec.Decode(&doc); err != nil {
				t.Fatalf("stderr is not a JSON document: %v\ngot:\n%s", err, stderr)
			}
			if dec.More() {
				t.Errorf("stderr carries more than one JSON document; got:\n%s", stderr)
			}

			// The document must keep the load's warning.
			if !strings.Contains(string(doc), "W_ANNOTATION_SHADOWED") {
				t.Errorf("the one document should carry the load warning; got:\n%s", doc)
			}
			if !strings.Contains(string(doc), "E_CONSTRAINT_FAIL") {
				t.Errorf("the one document should carry the data-phase error; got:\n%s", doc)
			}
		})
	}
}

// Of 130 warnings, validate prints 100 and a note that counts the 30 it dropped, and exits 0.
func TestValidate_KeepsAHundredLoadWarnings(t *testing.T) {
	t.Parallel()

	var base, doc strings.Builder
	for i := range 130 {
		fmt.Fprintf(&base, "    p%03d Timestamp @writeOnce\n", i)
		fmt.Fprintf(&doc, "    p%03d Timestamp\n", i)
	}
	schemaPath := filepath.Join(t.TempDir(), "warn130.yammm")
	src := "schema \"many\"\n\nabstract type Base {\n    id String primary\n" + base.String() +
		"}\n\ntype Doc extends Base {\n" + doc.String() + "}\n"
	if err := os.WriteFile(schemaPath, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}

	code, stderr := executeCmdStderr(t, "validate", schemaPath)
	if code != cli.ExitOK {
		t.Errorf("exit code = %d, want %d", code, cli.ExitOK)
	}
	if got := strings.Count(stderr, "warning[W_ANNOTATION_SHADOWED]"); got != 100 {
		t.Errorf("validate printed %d warnings, want 100", got)
	}
	if !strings.Contains(stderr, "note: 30 more issue(s) dropped at an issue limit") {
		t.Error("stderr carries no note counting the 30 dropped warnings")
	}
}
