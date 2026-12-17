package lsp

import (
	"context"

	"github.com/creachadair/jrpc2"
	"github.com/creachadair/jrpc2/handler"

	"github.com/simon-lentz/yammm/internal/lsp/hover"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
)

func handleHover(ws Resolver) jrpc2.Handler {
	return handler.New(func(ctx context.Context, params *protocol.HoverParams) (*protocol.Hover, error) {
		unit := ws.ResolveUnit(ctx, params.TextDocument.URI, int(params.Position.Line), int(params.Position.Character))
		if unit == nil {
			return nil, ctx.Err()
		}

		result, err := hover.AtPosition(unit.Snapshot, unit.Doc, unit.LocalLine, unit.LocalChar)
		if err != nil || result == nil {
			return result, err //nolint:wrapcheck // thin dispatch to internal package
		}

		if unit.Remap != nil {
			result.Range = unit.Remap.RemapRangePtr(result.Range)
		}
		return result, nil
	})
}
