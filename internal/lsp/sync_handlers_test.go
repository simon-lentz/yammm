package lsp

import (
	"io"
	"log/slog"
	"testing"

	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/testutil"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The language ID decides how a document is read, whatever its file's extension.
func TestHandleDidOpen_RoutesByLanguageID(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		uri, languageID string
		yammm, markdown []string
	}{
		{"file:///a.yammm", "yammm", []string{"file:///a.yammm"}, nil},
		{"file:///a.mdown", "markdown", nil, []string{"file:///a.mdown"}},
		{"file:///a.md", "yammm", []string{"file:///a.md"}, nil},
		{"file:///a.md", "plaintext", nil, nil},
	} {
		dm := &fakeDocManager{}
		err := callHandler(t, handleDidOpen(dm, testutil.DiscardLogger()), &protocol.DidOpenTextDocumentParams{
			TextDocument: protocol.TextDocumentItem{URI: tt.uri, LanguageID: tt.languageID, Version: 1, Text: "x"},
		}, nil)
		require.NoError(t, err)
		assert.Equal(t, tt.yammm, dm.openCalls, "%s as %s", tt.uri, tt.languageID)
		assert.Equal(t, tt.markdown, dm.markdownOpenCalls, "%s as %s", tt.uri, tt.languageID)
	}
}

func TestHandleDidChange_ExtractsFullSyncText(t *testing.T) {
	t.Parallel()
	dm := &fakeDocManager{}
	h := handleDidChange(dm, testutil.DiscardLogger())
	err := callHandler(t, h, &protocol.DidChangeTextDocumentParams{
		TextDocument: protocol.VersionedTextDocumentIdentifier{
			TextDocumentIdentifier: protocol.TextDocumentIdentifier{URI: "file:///test.yammm"},
			Version:                2,
		},
		ContentChanges: []protocol.ContentChange{{Text: "new content"}},
	}, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"file:///test.yammm"}, dm.changeCalls)
}

func TestHandleDidClose_CallsCloseDocument(t *testing.T) {
	t.Parallel()
	dm := &fakeDocManager{}
	h := handleDidClose(dm, testutil.DiscardLogger())
	err := callHandler(t, h, &protocol.DidCloseTextDocumentParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: "file:///test.yammm"},
	}, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"file:///test.yammm"}, dm.closeCalls)
}

func TestHandleDidChange_IncrementalIgnored(t *testing.T) {
	t.Parallel()

	dm := &fakeDocManager{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := handleDidChange(dm, logger)

	changeRange := protocol.Range{
		Start: protocol.Position{Line: 0, Character: 0},
		End:   protocol.Position{Line: 0, Character: 5},
	}
	params := protocol.DidChangeTextDocumentParams{
		TextDocument: protocol.VersionedTextDocumentIdentifier{
			TextDocumentIdentifier: protocol.TextDocumentIdentifier{URI: "file:///test.yammm"},
			Version:                2,
		},
		ContentChanges: []protocol.ContentChange{
			{Range: &changeRange, Text: "hello"},
		},
	}

	err := callHandler(t, h, params, nil)
	require.NoError(t, err)
	assert.Empty(t, dm.changeCalls, "ChangeDocument should not be called for incremental changes")
}
