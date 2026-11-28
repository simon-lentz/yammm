package testutil

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/internal/lsp/internal/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/internal/lsputil"
	"github.com/simon-lentz/yammm/location"
)

// DocumentAt resolves path as the workspace resolves an open document's, under
// the URI the client would send for it. A path the resolver refuses has the
// zero identity.
func DocumentAt(path string, text []byte) analysis.Document {
	doc := analysis.Document{URI: lsputil.PathToURI(path), Text: text}
	if id, host, err := location.ResolveSourcePath(path); err == nil {
		doc.ID, doc.Key = id, host
	}
	return doc
}

// AnalyzePaths analyzes entry with every overlay open, in key order, each
// resolved by [DocumentAt].
func AnalyzePaths(ctx context.Context, tb testing.TB, a *analysis.Analyzer, entry string, overlays map[string][]byte, moduleRoot string, importsAllowed bool) (*analysis.Snapshot, error) {
	tb.Helper()
	open := make([]analysis.Document, 0, len(overlays))
	for _, path := range slices.Sorted(maps.Keys(overlays)) {
		open = append(open, DocumentAt(path, overlays[path]))
	}
	snap, err := a.Analyze(ctx, DocumentAt(entry, overlays[entry]), open, analysis.Load{ModuleRoot: moduleRoot, NoImports: !importsAllowed})
	if err != nil {
		return snap, fmt.Errorf("analyze %s: %w", entry, err)
	}
	return snap, nil
}
