package cli

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/schema"
)

// A cancellation at any check, in the read, the validation, the build or the graph's check, draws one issue.
func TestAssembleGraph_ACancellationDrawsOneIssue(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), teamSchema, "t.yammm")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	var paths []string
	for i, doc := range []string{
		`{"Team": [{"id": "t1", "name": "A"}], "Person": [{"id": "p1"}]}`,
		`{"Team": [{"id": "t2", "name": "B"}], "Person": [{"id": "p2"}]}`,
	} {
		p := filepath.Join(dir, []string{"a.json", "b.json"}[i])
		if err := os.WriteFile(p, []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	counts := cancellationCounts(t, func(ctx context.Context) diag.Result {
		cmd := &cobra.Command{}
		cmd.SetContext(ctx)
		sink := NewDiagnosticSink(io.Discard, FormatText, true, false)
		if _, err := AssembleGraph(cmd, sink, s, paths, nil); err != nil { //nolint:contextcheck // AssembleGraph reads ctx from cmd
			t.Fatal(err)
		}
		return sink.Result()
	})
	for i, got := range counts {
		if got != 1 {
			t.Errorf("cancelled at check %d of %d: %d E_CONTEXT_CANCELLED, want 1", i+1, len(counts), got)
		}
	}
}
