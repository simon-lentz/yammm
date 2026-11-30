package lsp

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/simon-lentz/yammm/internal/lsp/internal/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/internal/docstate"
	"github.com/simon-lentz/yammm/internal/lsp/internal/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/internal/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/internal/testutil"
	"github.com/simon-lentz/yammm/internal/lsp/internal/workspace"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHandleDefinition_NilUnit(t *testing.T) {
	t.Parallel()
	h := handleDefinition(&fakeResolver{unit: nil}, testutil.DiscardLogger())
	var result any
	err := callHandler(t, h, &protocol.DefinitionParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: "file:///test.yammm"},
			Position:     protocol.Position{Line: 0, Character: 0},
		},
	}, &result)
	require.NoError(t, err)
	assert.Nil(t, result)
}

func TestHandleDefinition_WithUnit(t *testing.T) {
	t.Parallel()

	// The document is opened through a linked directory, so the URI the
	// client sent is not the URI its identity's path would give.
	const content = "schema \"test\"\n\ntype Person {\n\tname String primary\n}\n"
	dir := t.TempDir()
	realDir := filepath.Join(dir, "real")
	require.NoError(t, os.Mkdir(realDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(realDir, "test.yammm"), []byte(content), 0o600))
	link := filepath.Join(dir, "link")
	if err := os.Symlink(realDir, link); err != nil {
		t.Skip("symlinks not supported: " + err.Error())
	}
	path := filepath.Join(link, "test.yammm")
	snapshot, err := testutil.AnalyzePaths(t.Context(), t, analysis.NewAnalyzer(testutil.DiscardLogger()),
		path, map[string][]byte{path: []byte(content)}, link, true)
	require.NoError(t, err)
	doc := &docstate.Snapshot{URI: snapshot.EntryURI, Version: 1, Text: content}
	require.NotEqual(t, lsputil.PathToURI(snapshot.EntrySourceID.String()), doc.URI)

	h := handleDefinition(&fakeResolver{
		unit: &workspace.Unit{
			Snapshot:  snapshot,
			Doc:       doc,
			LocalLine: 2, // "type Person {"
			LocalChar: 7, // cursor on "Person"
		},
	}, testutil.DiscardLogger())

	var result *protocol.Location
	err = callHandler(t, h, &protocol.DefinitionParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: doc.URI},
			Position:     protocol.Position{Line: 2, Character: 7},
		},
	}, &result)

	require.NoError(t, err)
	require.NotNil(t, result, "expected non-nil location")
	assert.Equal(t, doc.URI, result.URI, "a location in the open document carries the URI the client sent")
}

// TestHandleDefinition_CrossSchemaImport verifies that go-to-definition on a
// qualified type reference (region.Region) navigates to the type definition
// in the imported schema file.
func TestHandleDefinition_CrossSchemaImport(t *testing.T) {
	t.Parallel()

	_, doc, tmpDir := buildCrossSchemaSnapshot(t)

	// The import is open under a client URI distinct from PathToURI(foundationPath),
	// the URI of the file: a location in it carries the URI the client sent.
	foundationPath := filepath.Join(tmpDir, "foundation.yammm")
	foundationURI := "file:///client/foundation.yammm"
	require.NotEqual(t, lsputil.PathToURI(foundationPath), foundationURI)
	foundationText, err := os.ReadFile(foundationPath)
	require.NoError(t, err)
	entryPath := filepath.Join(tmpDir, "entry.yammm")
	entry := testutil.DocumentAt(entryPath, []byte(doc.Text))
	foundation := testutil.DocumentAt(foundationPath, foundationText)
	foundation.URI = foundationURI
	snapshot, err := analysis.NewAnalyzer(nil).Analyze(t.Context(), entry, []analysis.Document{entry, foundation}, analysis.Load{ModuleRoot: tmpDir})
	require.NoError(t, err)

	// Entry line 4: "type Listing extends region.Region {"
	// Character 28 is on 'R' of 'Region'.
	h := handleDefinition(&fakeResolver{
		unit: &workspace.Unit{
			Snapshot:  snapshot,
			Doc:       doc,
			LocalLine: 4,
			LocalChar: 28,
		},
	}, testutil.DiscardLogger())

	var result *protocol.Location
	err = callHandler(t, h, &protocol.DefinitionParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: doc.URI},
			Position:     protocol.Position{Line: 4, Character: 28},
		},
	}, &result)

	require.NoError(t, err)
	require.NotNil(t, result, "definition should resolve to the imported type")
	assert.Equal(t, foundationURI, result.URI,
		"definition should point to the imported schema file")
}

// A supertype named twice is one edge, and each spelling still answers at its own
// position.
func TestHandleDefinition_SecondSpellingOfARepeatedSupertype(t *testing.T) {
	t.Parallel()

	snapshot, doc, tmpDir := buildCrossSchemaSnapshotOf(t, "schema \"entry\"\n\nimport \"./foundation\" as region\n\ntype Listing extends region.Region, region.Region {\n\textra String\n}\n")

	foundationPath := filepath.Join(tmpDir, "foundation.yammm")
	for _, char := range []int{28, 43} {
		h := handleDefinition(&fakeResolver{
			unit: &workspace.Unit{
				Snapshot:  snapshot,
				Doc:       doc,
				LocalLine: 4,
				LocalChar: char,
			},
		}, testutil.DiscardLogger())

		var result *protocol.Location
		err := callHandler(t, h, &protocol.DefinitionParams{
			TextDocumentPositionParams: protocol.TextDocumentPositionParams{
				TextDocument: protocol.TextDocumentIdentifier{URI: doc.URI},
				Position:     protocol.Position{Line: 4, Character: uint32(char)},
			},
		}, &result)
		if err != nil {
			t.Fatal(err)
		}
		if result == nil || result.URI != lsputil.PathToURI(foundationPath) {
			t.Errorf("definition at character %d = %+v, want %s", char, result, foundationPath)
		}
	}
}
