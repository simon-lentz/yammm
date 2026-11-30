package definition_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/simon-lentz/yammm/internal/yammmtest/sourcetest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"

	"github.com/simon-lentz/yammm/internal/lsp/internal/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/internal/definition"
	"github.com/simon-lentz/yammm/internal/lsp/internal/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/internal/symbols"
	"github.com/simon-lentz/yammm/internal/lsp/internal/testutil"
)

// analyzeOpen analyzes src as the one open document at a path in a fresh
// directory, and returns the snapshot and that document's URI.
func analyzeOpen(t *testing.T, src string) (*analysis.Snapshot, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.yammm")
	snap, err := testutil.AnalyzePaths(t.Context(), t, analysis.NewAnalyzer(nil), path, map[string][]byte{path: []byte(src)}, filepath.Dir(path), true)
	require.NoError(t, err)
	return snap, testutil.DocumentAt(path, nil).URI
}

func typeSymbol(t *testing.T, snap *analysis.Snapshot, name string) *symbols.Symbol {
	t.Helper()
	sym := snap.FindSymbolByName(snap.EntrySourceID, name, symbols.SymbolType)
	require.NotNil(t, sym, "no type symbol %s", name)
	return sym
}

func TestResolveSymbol_LocalType(t *testing.T) {
	t.Parallel()

	snap, uri := analyzeOpen(t, "schema \"test\"\n\ntype Person {\n    id String primary\n    name String\n}")
	sym := typeSymbol(t, snap, "Person")

	loc := definition.ResolveSymbol(snap, sym)
	require.NotNil(t, loc)
	assert.Equal(t, uri, loc.URI, "a location in the open document carries the URI the client sent")

	// The selection span comes from the parser. Verify that LSP range is
	// 0-indexed and matches the name span position.
	assert.Equal(t, lsputil.ToUInteger(sym.Selection.Start.Line-1), loc.Range.Start.Line)
}

func TestResolveReference_NotFound(t *testing.T) {
	t.Parallel()

	sourceID := sourcetest.ID("test://schema.yammm")

	// Create empty snapshot - ResolveTypeReference will return nil
	snapshot := &analysis.Snapshot{
		Root:            "/test",
		SymbolsBySource: map[location.SourceID]*symbols.SymbolIndex{},
	}

	// Reference to a non-existent type
	ref := &symbols.ReferenceSymbol{
		TargetName: "NonExistent",
		Qualifier:  "",
		Span:       location.Span{Source: sourceID, Start: location.Position{Line: 5, Column: 10}, End: location.Position{Line: 5, Column: 20}},
	}

	loc := definition.ResolveReference(snapshot, ref, sourceID)
	assert.Nil(t, loc, "expected nil result for unresolved reference")
}

func TestSymbolToLocation(t *testing.T) {
	t.Parallel()

	snap, uri := analyzeOpen(t, "schema \"test\"\n\ntype Customer {\n    id String primary\n}")
	sym := typeSymbol(t, snap, "Customer")

	loc := definition.SymbolToLocation(snap, sym)
	require.NotNil(t, loc)
	assert.Equal(t, uri, loc.URI)

	// Should use selection span converted to 0-indexed LSP coordinates.
	assert.Equal(t, lsputil.ToUInteger(sym.Selection.Start.Line-1), loc.Range.Start.Line)
}

// A symbol in a source with neither an open document nor a file has no
// location: an identity's text is never written as a URI.
func TestSymbolToLocation_ASourceWithNoURIHasNoLocation(t *testing.T) {
	t.Parallel()

	src := "schema \"test\"\n\ntype Customer {\n    id String primary\n}"
	s, err := schema.LoadString(t.Context(), src, "types.yammm")
	require.NoError(t, err)
	typ, ok := s.Type("Customer")
	require.True(t, ok)
	reg := lsputil.NewTexts()
	require.NoError(t, reg.Register(s.SourceID(), []byte(src)))
	sym := &symbols.Symbol{Name: "Customer", Kind: symbols.SymbolType, SourceID: s.SourceID(), Range: typ.Span(), Selection: typ.NameSpan()}

	assert.Nil(t, definition.SymbolToLocation(&analysis.Snapshot{Sources: reg}, sym))
}

func TestSymbolToLocation_NilSymbol(t *testing.T) {
	t.Parallel()

	loc := definition.SymbolToLocation(nil, nil)
	assert.Nil(t, loc, "expected nil location for nil symbol")
}

func TestSymbolToLocation_ZeroRange(t *testing.T) {
	t.Parallel()

	sourceID := sourcetest.ID("test://types.yammm")

	sym := &symbols.Symbol{
		Name:     "NoRange",
		Kind:     symbols.SymbolType,
		SourceID: sourceID,
		Range:    location.Span{}, // zero span
	}

	loc := definition.SymbolToLocation(nil, sym)
	assert.Nil(t, loc, "expected nil location for symbol with zero range")
}

// An import alias resolves to the imported schema, closed or open: the URI of
// the host path its file was read from, or the URI of the open document that
// holds it.
func TestResolveSymbol_AnImportGoesToTheImportedSchema(t *testing.T) {
	t.Parallel()
	for _, openDep := range []bool{false, true} {
		dir := t.TempDir()
		dep := filepath.Join(dir, "dep.yammm")
		depText := []byte("schema \"dep\"\n\ntype T {\n\tid String primary\n}\n")
		require.NoError(t, os.WriteFile(dep, depText, 0o600))
		entry := filepath.Join(dir, "main.yammm")
		overlays := map[string][]byte{entry: []byte("schema \"main\"\n\nimport \"./dep\" as d\n\ntype U extends d.T {\n}\n")}
		if openDep {
			overlays[dep] = depText
		}
		snap, err := testutil.AnalyzePaths(t.Context(), t, analysis.NewAnalyzer(nil), entry, overlays, dir, true)
		require.NoError(t, err)
		imp := snap.FindSymbolByName(snap.EntrySourceID, "d", symbols.SymbolImport)
		require.NotNil(t, imp, "no import symbol d")
		loc := definition.ResolveSymbol(snap, imp)
		require.NotNil(t, loc, "open %t: the import resolved to nothing", openDep)
		want := testutil.DocumentAt(dep, nil).URI
		if !openDep {
			_, host, err := location.ResolveSourcePath(dep)
			require.NoError(t, err)
			want = lsputil.PathToURI(host)
		}
		assert.Equal(t, want, loc.URI, "open %t", openDep)
	}
}
