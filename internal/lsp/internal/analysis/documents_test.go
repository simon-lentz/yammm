package analysis

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/lsp/internal/lsputil"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

// analyzePaths analyzes entry with every overlay open, in key order, each
// resolved as the workspace resolves an open document's, under the URI the
// client would send for it. testutil.AnalyzePaths is this for the packages
// that may import testutil, which imports this one.
func analyzePaths(ctx context.Context, tb testing.TB, a *Analyzer, entry string, overlays map[string][]byte, moduleRoot string, importsAllowed bool) (*Snapshot, error) {
	tb.Helper()
	at := func(path string) Document {
		doc := Document{URI: lsputil.PathToURI(path), Text: overlays[path]}
		if id, host, err := location.ResolveSourcePath(path); err == nil {
			doc.ID, doc.Key = id, host
		}
		return doc
	}
	open := make([]Document, 0, len(overlays))
	for _, path := range slices.Sorted(maps.Keys(overlays)) {
		open = append(open, at(path))
	}
	return a.Analyze(ctx, at(entry), open, Load{ModuleRoot: moduleRoot, NoImports: !importsAllowed})
}

// A closed import's diagnostics are published under the URI of its file as the
// disk spells it: an NFD name stays NFD, though its identity is in NFC.
func TestAnalyze_AClosedImportIsPublishedUnderItsFilesSpelling(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dep := filepath.Join(dir, "café.yammm")
	if err := os.WriteFile(dep, []byte("schema \"dep\"\n\ntype T {\n\tid String primary\n\tx Missing\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	spelled, err := yammmtest.DiskSpelling(dep)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(spelled, "café.yammm") {
		t.Skipf("the filesystem stores the name as %q", filepath.Base(spelled))
	}
	entry := filepath.Join(dir, "main.yammm")
	text := []byte("schema \"main\"\n\nimport \"./café\" as d\n\ntype U extends d.T {\n}\n")
	snap, _ := analyzePaths(t.Context(), t, NewAnalyzer(nil), entry, map[string][]byte{entry: text}, dir, true)
	want := lsputil.PathToURI(spelled)
	for _, d := range snap.LSPDiagnostics {
		if strings.Contains(d.Diagnostic.Message, "Missing") && d.URI == want {
			return
		}
	}
	t.Errorf("no diagnostic of the import under %s: %+v", want, snap.LSPDiagnostics)
}
