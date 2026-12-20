// Package testutil holds what the tests of several language server packages share.
package testutil

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/lsp/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/docstate"
	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
	"github.com/simon-lentz/yammm/location"
)

// DocumentAt resolves path as the workspace resolves an open document's, under the URI the client would send
// for it. A path the resolver refuses has the zero identity.
func DocumentAt(path string, text []byte) analysis.Document {
	doc := analysis.Document{URI: lsputil.PathToURI(path), Text: text}
	if id, host, err := location.ResolveSourcePath(path); err == nil {
		doc.ID, doc.Key = id, host
	}
	return doc
}

// AnalyzeFile analyzes the file at path as the one open document, with the imports on disk beside it. It
// returns the analysis and the document.
func AnalyzeFile(tb testing.TB, path string) (*analysis.Snapshot, *docstate.Snapshot) {
	tb.Helper()
	text, err := os.ReadFile(path)
	require.NoError(tb, err)
	return analyze(tb, path, text)
}

// AnalyzeText is [AnalyzeFile] for a document whose text is src and whose path holds no file.
func AnalyzeText(tb testing.TB, src string) (*analysis.Snapshot, *docstate.Snapshot) {
	tb.Helper()
	return analyze(tb, filepath.Join(tb.TempDir(), "main.yammm"), []byte(src))
}

func analyze(tb testing.TB, path string, text []byte) (*analysis.Snapshot, *docstate.Snapshot) {
	tb.Helper()
	entry := DocumentAt(path, text)
	snapshot, err := analysis.NewAnalyzer(slog.New(slog.DiscardHandler)).Analyze(tb.Context(), entry,
		[]analysis.Document{entry}, analysis.Load{ModuleRoot: filepath.Dir(entry.Key)})
	require.NoError(tb, err)
	return snapshot, &docstate.Snapshot{URI: entry.URI, Version: 1, Text: string(text)}
}
