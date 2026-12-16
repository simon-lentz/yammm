package lsp

import (
	"context"
	"log/slog"

	"github.com/creachadair/jrpc2"
	"github.com/creachadair/jrpc2/handler"

	"github.com/simon-lentz/yammm/internal/lsp/completion"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
)

func handleCompletion(ws Resolver, logger *slog.Logger) jrpc2.Handler {
	return handler.New(func(ctx context.Context, params *protocol.CompletionParams) ([]protocol.CompletionItem, error) {
		unit := ws.ResolveUnit(ctx, params.TextDocument.URI, int(params.Position.Line), int(params.Position.Character))
		if unit == nil {
			return nil, ctx.Err()
		}

		items := completion.Complete(unit.Snapshot, unit.Doc, unit.LocalLine, unit.LocalChar,
			logger)
		return items, nil
	})
}
