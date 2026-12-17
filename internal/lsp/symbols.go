package lsp

import (
	"context"
	"log/slog"

	"github.com/creachadair/jrpc2"
	"github.com/creachadair/jrpc2/handler"

	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/symbols"
	"github.com/simon-lentz/yammm/internal/lsp/workspace"
)

func handleDocumentSymbol(ws Resolver, logger *slog.Logger) jrpc2.Handler {
	return handler.New(func(ctx context.Context, params *protocol.DocumentSymbolParams) ([]protocol.DocumentSymbol, error) {
		uri := params.TextDocument.URI
		logger.Debug("documentSymbol request", "uri", uri)

		units := ws.ResolveAllUnits(ctx, uri)
		if units == nil {
			return nil, ctx.Err()
		}

		var allSymbols []protocol.DocumentSymbol
		for _, unit := range units {
			s := unit.Snapshot
			syms := symbols.BuildDocumentSymbols(s.SymbolIndexAt(s.EntrySourceID), s.Sources)
			if len(syms) > 0 && unit.Remap != nil {
				syms = workspace.RemapDocumentSymbolRanges(syms, unit.Remap)
			}
			allSymbols = append(allSymbols, syms...)
		}
		return allSymbols, nil
	})
}
