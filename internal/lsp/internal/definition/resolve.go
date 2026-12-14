// Package definition resolves symbols and references to LSP Locations from an analysis alone.
package definition

import (
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"

	"github.com/simon-lentz/yammm/internal/lsp/internal/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/internal/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/internal/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/internal/symbols"
)

// SymbolToLocation returns a symbol's location, or nil for a symbol with no range or in a source with no URI.
func SymbolToLocation(snapshot *analysis.Snapshot, sym *symbols.Symbol) *protocol.Location {
	if sym == nil || sym.Range.IsZero() {
		return nil
	}

	uri, ok := snapshot.SourceURI(sym.SourceID)
	if !ok {
		return nil
	}

	start, end, ok := lsputil.SpanToLSPRange(snapshot.Sources, sym.Selection)
	if !ok {
		return &protocol.Location{
			URI: uri,
			Range: protocol.Range{
				Start: protocol.Position{
					Line:      lsputil.ToUInteger(sym.Selection.Start.Line - 1),
					Character: lsputil.ToUInteger(sym.Selection.Start.Column - 1),
				},
				End: protocol.Position{
					Line:      lsputil.ToUInteger(sym.Selection.End.Line - 1),
					Character: lsputil.ToUInteger(sym.Selection.End.Column - 1),
				},
			},
		}
	}

	return &protocol.Location{
		URI: uri,
		Range: protocol.Range{
			Start: protocol.Position{Line: lsputil.ToUInteger(start[0]), Character: lsputil.ToUInteger(start[1])},
			End:   protocol.Position{Line: lsputil.ToUInteger(end[0]), Character: lsputil.ToUInteger(end[1])},
		},
	}
}

// ResolveReference returns the location of the symbol ref names, or nil when it does not resolve.
func ResolveReference(
	snapshot *analysis.Snapshot,
	ref *symbols.ReferenceSymbol,
	fromSourceID location.SourceID,
) *protocol.Location {
	targetSym := snapshot.ResolveTypeReference(ref, fromSourceID)
	if targetSym == nil {
		return nil
	}

	return SymbolToLocation(snapshot, targetSym)
}

// ResolveSymbol answers a definition request on a declaration with the symbol's own location, and on an
// import alias with the imported schema's. It returns nil when there is none.
func ResolveSymbol(
	snapshot *analysis.Snapshot,
	sym *symbols.Symbol,
) *protocol.Location {
	switch sym.Kind {
	case symbols.SymbolImport:
		return resolveImport(snapshot, sym)
	default:
		return SymbolToLocation(snapshot, sym)
	}
}

func resolveImport(snapshot *analysis.Snapshot, sym *symbols.Symbol) *protocol.Location {
	imp, ok := sym.Data.(schema.Import)
	if !ok {
		return nil
	}

	importedSchema := imp.Schema()
	uri, ok := snapshot.SourceURI(importedSchema.SourceID())
	if !ok {
		return nil
	}
	schemaSpan := importedSchema.Span()

	start, end, ok := lsputil.SpanToLSPRange(snapshot.Sources, schemaSpan)
	if ok {
		return &protocol.Location{
			URI: uri,
			Range: protocol.Range{
				Start: protocol.Position{Line: lsputil.ToUInteger(start[0]), Character: lsputil.ToUInteger(start[1])},
				End:   protocol.Position{Line: lsputil.ToUInteger(end[0]), Character: lsputil.ToUInteger(end[1])},
			},
		}
	}

	if !schemaSpan.IsZero() {
		return &protocol.Location{
			URI: uri,
			Range: protocol.Range{
				Start: protocol.Position{
					Line:      lsputil.ToUInteger(schemaSpan.Start.Line - 1),
					Character: lsputil.ToUInteger(schemaSpan.Start.Column - 1),
				},
				End: protocol.Position{
					Line:      lsputil.ToUInteger(schemaSpan.End.Line - 1),
					Character: lsputil.ToUInteger(schemaSpan.End.Column - 1),
				},
			},
		}
	}

	return &protocol.Location{
		URI:   uri,
		Range: protocol.Range{},
	}
}
