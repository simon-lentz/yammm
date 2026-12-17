package lsp

import (
	"context"
	"log/slog"

	"github.com/creachadair/jrpc2"
	"github.com/creachadair/jrpc2/handler"

	"github.com/simon-lentz/yammm/internal/lsp/definition"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
)

func handleDefinition(ws Resolver, logger *slog.Logger) jrpc2.Handler {
	return handler.New(func(ctx context.Context, params *protocol.DefinitionParams) (*protocol.Location, error) {
		unit := ws.ResolveUnit(ctx, params.TextDocument.URI, int(params.Position.Line), int(params.Position.Character))
		if unit == nil {
			return nil, ctx.Err()
		}

		loc := definition.AtPosition(unit.Snapshot, unit.Doc, unit.LocalLine, unit.LocalChar, logger)
		if loc == nil {
			return nil, nil
		}

		// A block's locations go out under the markdown document's URI in the block's own coordinates.
		if unit.Remap != nil && loc.URI == unit.Remap.DocumentURI() {
			loc.Range = unit.Remap.RemapRange(loc.Range)
		}

		return loc, nil
	})
}
