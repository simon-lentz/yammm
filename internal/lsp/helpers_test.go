package lsp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/creachadair/jrpc2"

	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/lsp/internal/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/internal/docstate"
	"github.com/simon-lentz/yammm/internal/lsp/internal/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/internal/symbols"
	"github.com/simon-lentz/yammm/internal/lsp/internal/testutil"
	"github.com/simon-lentz/yammm/internal/lsp/internal/workspace"

	"github.com/stretchr/testify/require"
)

// Compile-time interface satisfaction checks.
var (
	_ Resolver        = (*fakeResolver)(nil)
	_ DocumentManager = (*fakeDocManager)(nil)
	_ Resolver        = (*workspace.Workspace)(nil)
	_ DocumentManager = (*workspace.Workspace)(nil)
)

// fakeResolver implements Resolver with settable return values.
// Place in test files since it's only used for handler unit tests.
type fakeResolver struct {
	unit    *workspace.Unit
	units   []workspace.Unit
	docSnap *docstate.Snapshot
}

func (f *fakeResolver) ResolveUnit(_ string, _, _ int, _ bool) *workspace.Unit {
	return f.unit
}

func (f *fakeResolver) ResolveAllUnits(_ string) []workspace.Unit {
	return f.units
}

func (f *fakeResolver) GetDocumentSnapshot(_ string) *docstate.Snapshot {
	return f.docSnap
}

// fakeDocManager implements DocumentManager with call tracking.
type fakeDocManager struct {
	openCalls   []string
	changeCalls []string
	closeCalls  []string
}

func (f *fakeDocManager) OpenDocument(uri string, _ int, _ string) {
	f.openCalls = append(f.openCalls, uri)
}

func (f *fakeDocManager) ChangeDocument(uri string, _ int, _ string) {
	f.changeCalls = append(f.changeCalls, uri)
}

func (f *fakeDocManager) CloseDocument(uri string)                  { f.closeCalls = append(f.closeCalls, uri) }
func (f *fakeDocManager) FileChanged(_ string, _ protocol.UInteger) {}
func (f *fakeDocManager) AddRoot(_ string)                          {}
func (f *fakeDocManager) RemoveRoot(_ string)                       {}
func (f *fakeDocManager) ReanalyzeOpenDocuments()                   {}

// callHandler invokes a jrpc2.Handler with the given params and decodes the result.
func callHandler(t *testing.T, h jrpc2.Handler, params any, result any) error {
	t.Helper()
	data, err := json.Marshal(params)
	require.NoError(t, err)
	req, err := jrpc2.ParseRequests([]byte(`{"jsonrpc":"2.0","id":1,"method":"test","params":` + string(data) + `}`))
	require.NoError(t, err)
	require.Len(t, req, 1)
	resp, err := h(t.Context(), req[0].ToRequest())
	if err != nil {
		return err
	}
	if result != nil && resp != nil {
		respData, jsonErr := json.Marshal(resp)
		require.NoError(t, jsonErr)
		require.NoError(t, json.Unmarshal(respData, result))
	}
	return nil
}

// buildTestSnapshot analyzes a document with a type symbol at a known
// position, open at a path in a fresh directory, and returns the snapshot and
// the document.
//
// Source layout (0-indexed lines):
//
//	0: schema "test"
//	1: (empty)
//	2: type Person {
//	3:     name String primary
//	4: }
func buildTestSnapshot(t *testing.T) (*analysis.Snapshot, *docstate.Snapshot) {
	t.Helper()

	const content = "schema \"test\"\n\ntype Person {\n\tname String primary\n}\n"
	path := filepath.Join(t.TempDir(), "test.yammm")
	snapshot, err := testutil.AnalyzePaths(t.Context(), t, analysis.NewAnalyzer(testutil.DiscardLogger()),
		path, map[string][]byte{path: []byte(content)}, filepath.Dir(path), true)
	require.NoError(t, err, "schema should load without errors")
	snapshot.EntryVersion = 1

	// Verify the symbol index contains the expected symbols so callers
	// can rely on hover, definition, and completion finding them.
	idx := snapshot.SymbolIndexAt(snapshot.EntrySourceID)
	require.NotNil(t, idx, "the entry must have a symbol index")
	require.NotNil(t, idx.FindByName("test", symbols.SymbolSchema),
		"symbol index should contain schema symbol 'test'")
	personSym := idx.FindByName("Person", symbols.SymbolType)
	require.NotNil(t, personSym, "symbol index should contain type symbol 'Person'")
	typ, ok := snapshot.Schema.Type("Person")
	require.True(t, ok, "schema should contain type Person")
	require.Equal(t, typ, personSym.Data, "Person symbol should reference the parsed type")

	doc := &docstate.Snapshot{
		URI:     snapshot.EntryURI,
		Version: 1,
		Text:    content,
	}

	return snapshot, doc
}

// buildCrossSchemaSnapshot creates a snapshot with cross-schema imports using
// the real analyzer. It writes two schema files to a temp dir:
//   - foundation.yammm: defines a Region type with properties
//   - entry.yammm: imports foundation as "region" and extends region.Region
//
// Returns the snapshot (with resolved imports and symbol indices), docSnapshot
// for the entry file, and the canonicalized temp dir.
func buildCrossSchemaSnapshot(t *testing.T) (*analysis.Snapshot, *docstate.Snapshot, string) {
	t.Helper()
	return buildCrossSchemaSnapshotOf(t, "schema \"entry\"\n\nimport \"./foundation\" as region\n\ntype Listing extends region.Region {\n\textra String\n}\n")
}

// buildCrossSchemaSnapshotOf is [buildCrossSchemaSnapshot] over the given entry text.
func buildCrossSchemaSnapshotOf(t *testing.T, entryContent string) (*analysis.Snapshot, *docstate.Snapshot, string) {
	t.Helper()

	tmpDir := t.TempDir()
	// Canonicalize for macOS /var → /private/var symlink.
	tmpDir, err := filepath.EvalSymlinks(tmpDir)
	require.NoError(t, err)

	foundationContent := "schema \"foundation\"\n\ntype Region {\n\tarea_code String primary\n\tname String\n}\n"

	foundationPath := filepath.Join(tmpDir, "foundation.yammm")
	entryPath := filepath.Join(tmpDir, "entry.yammm")

	require.NoError(t, os.WriteFile(foundationPath, []byte(foundationContent), 0o600))
	require.NoError(t, os.WriteFile(entryPath, []byte(entryContent), 0o600))

	analyzer := analysis.NewAnalyzer(testutil.DiscardLogger())
	overlays := map[string][]byte{
		entryPath: []byte(entryContent),
	}

	snapshot, err := testutil.AnalyzePaths(t.Context(), t, analyzer, entryPath, overlays, tmpDir, true)
	require.NoError(t, err)
	require.NotNil(t, snapshot)
	require.False(t, snapshot.Schema.IsZero(), "schema should parse successfully")
	require.NoError(t, diagtest.Err(snapshot.Result), "schema should have no errors")

	doc := &docstate.Snapshot{
		URI:     snapshot.EntryURI,
		Version: 1,
		Text:    entryContent,
	}

	return snapshot, doc, tmpDir
}

// completionLabels extracts just the Label field from completion items for diagnostics.
func completionLabels(items []protocol.CompletionItem) []string {
	labels := make([]string, len(items))
	for i, item := range items {
		labels[i] = item.Label
	}
	return labels
}
