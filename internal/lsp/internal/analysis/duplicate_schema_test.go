package analysis

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/lsp/internal/lsputil"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// An entry that imports a schema of its own name is refused at its schema
// declaration, and the refusal keeps the related location of the import's
// declaration, under the URI of the import's file when no document holds it.
func TestAnalyze_AnImportOfTheEntrysNameKeepsItsRelatedLocation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.yammm")
	dep := filepath.Join(dir, "dep.yammm")
	if err := os.WriteFile(dep, []byte("schema \"one\"\n\ntype A {\n\tid String primary\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	depOnDisk, err := yammmtest.DiskSpelling(dep)
	if err != nil {
		t.Fatal(err)
	}
	overlays := map[string][]byte{entry: []byte("schema \"one\"\n\nimport \"./dep\" as d\n\ntype B {\n\tid String primary\n}\n")}

	snap, err := analyzePaths(t.Context(), t, NewAnalyzer(nil), entry, overlays, dir, true)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, d := range snap.LSPDiagnostics {
		if d.Diagnostic.Code == nil || d.Diagnostic.Code.Value != diag.E_DUPLICATE_SCHEMA.String() {
			continue
		}
		found = true
		if d.URI != lsputil.PathToURI(entry) {
			t.Errorf("published under %s, want the entry's URI", d.URI)
		}
		if len(d.Diagnostic.RelatedInformation) != 1 || d.Diagnostic.RelatedInformation[0].Location.URI != lsputil.PathToURI(depOnDisk) {
			t.Errorf("related information %+v, want the import's declaration in %s", d.Diagnostic.RelatedInformation, dep)
		}
	}
	if !found {
		t.Fatalf("no E_DUPLICATE_SCHEMA among %+v", snap.LSPDiagnostics)
	}
}
