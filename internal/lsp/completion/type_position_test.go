package completion

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/lsp/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/testutil"
)

// A failed load still offers the types and datatypes the entry declares, as parsed.
func TestTypePositions_AFailedLoadCompletesTheParsedDeclarations(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.yammm")
	text := []byte("schema \"bad\"\n\ntype Word = String\n\ntype A {\n\tid String primary\n\tx Missing\n}\n")
	if err := os.WriteFile(bad, text, 0o600); err != nil {
		t.Fatal(err)
	}
	snap, err := testutil.AnalyzePaths(t.Context(), t, analysis.NewAnalyzer(nil), bad, map[string][]byte{bad: text}, dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if !snap.Schema.IsZero() {
		t.Fatal("the load must fail for this test to assert anything")
	}
	var types []string
	for _, it := range TypeCompletions(snap, snap.EntrySourceID, everyType) {
		types = append(types, it.Label)
	}
	if !slices.Equal(types, []string{"A"}) {
		t.Errorf("TypeCompletions = %q, want A", types)
	}
	if got := PropertyTypeCompletions(snap, snap.EntrySourceID); len(got) != len(BuiltinTypes)+1 || got[len(got)-1].Label != "Word" {
		t.Errorf("PropertyTypeCompletions = %d items, want the built-ins and Word", len(got))
	}
}

func TestPropertyTypeCompletions_ImportedDatatypesComeFromTheImport(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.yammm")
	text := []byte("schema \"main\"\n\nimport \"./parts\" as p\n\ntype Local = String\n\ntype A {\n\tid String primary\n\tx p.Word\n}\n")
	if err := os.WriteFile(entry, text, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "parts.yammm"), []byte("schema \"parts\"\n\ntype Word = String\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	snap, err := testutil.AnalyzePaths(t.Context(), t, analysis.NewAnalyzer(nil), entry, map[string][]byte{entry: text}, dir, true)
	if err != nil || diagtest.Err(snap.Result) != nil {
		t.Fatal(err, snap.Result)
	}
	var labels []string
	for _, it := range PropertyTypeCompletions(snap, snap.EntrySourceID) {
		labels = append(labels, it.Label)
	}
	if !slices.Contains(labels, "p.Word") || slices.Contains(labels, "p.Local") {
		t.Errorf("labels = %q", labels)
	}
}
