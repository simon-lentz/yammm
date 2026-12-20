// Package definition resolves symbols and references to LSP Locations from an analysis alone.
package definition

import (
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"

	"github.com/simon-lentz/yammm/internal/lsp/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/symbols"
)

// ResolveReference returns the location of the symbol ref names, or nil when it does not resolve.
func ResolveReference(
	snapshot *analysis.Snapshot,
	ref *symbols.ReferenceSymbol,
	fromSourceID location.SourceID,
) *protocol.Location {
	target := snapshot.ResolveTypeReference(ref, fromSourceID)
	if target == nil {
		return nil
	}
	return locate(snapshot, target.SourceID, target.Selection)
}

// ResolveSymbol answers a definition request on a declaration with the symbol's own location, and on an
// import alias with the imported schema's. It returns nil when there is none.
func ResolveSymbol(
	snapshot *analysis.Snapshot,
	sym *symbols.Symbol,
) *protocol.Location {
	if sym.Kind != symbols.SymbolImport {
		return locate(snapshot, sym.SourceID, sym.Selection)
	}
	imp, ok := sym.Data.(schema.Import)
	if !ok {
		return nil
	}
	return locate(snapshot, imp.Schema().SourceID(), imp.Schema().Span())
}

// locate returns span in the source id, or nil for a source with no URI.
func locate(snapshot *analysis.Snapshot, id location.SourceID, span location.Span) *protocol.Location {
	uri, ok := snapshot.SourceURI(id)
	if !ok {
		return nil
	}
	return &protocol.Location{URI: uri, Range: lsputil.SpanToProtocolRange(snapshot.Sources, span)}
}
