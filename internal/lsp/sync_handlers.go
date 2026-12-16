package lsp

import (
	"context"
	"log/slog"

	"github.com/creachadair/jrpc2"
	"github.com/creachadair/jrpc2/handler"

	"github.com/simon-lentz/yammm/internal/lsp/protocol"
)

func handleDidOpen(ws DocumentManager, logger *slog.Logger) jrpc2.Handler {
	return handler.New(func(_ context.Context, params *protocol.DidOpenTextDocumentParams) error {
		doc := params.TextDocument
		logger.Debug(
			"textDocument/didOpen",
			slog.String("uri", doc.URI),
			slog.String("languageId", doc.LanguageID),
			slog.Int("version", int(doc.Version)),
		)
		switch doc.LanguageID {
		case "yammm":
			ws.OpenDocument(doc.URI, int(doc.Version), doc.Text)
		case "markdown":
			ws.OpenMarkdownDocument(doc.URI, int(doc.Version), doc.Text)
		default:
			logger.Debug("ignoring a document of another language", slog.String("uri", doc.URI))
		}
		return nil
	})
}

func handleDidChange(ws DocumentManager, logger *slog.Logger) jrpc2.Handler {
	return handler.New(func(_ context.Context, params *protocol.DidChangeTextDocumentParams) error {
		uri := params.TextDocument.URI
		logger.Debug(
			"textDocument/didChange",
			slog.String("uri", uri),
			slog.Int("version", int(params.TextDocument.Version)),
		)
		text, ok := protocol.ExtractFullSyncText(params.ContentChanges)
		if !ok {
			logger.Warn("non-full-sync change ignored", slog.String("uri", uri))
			return nil
		}
		ws.ChangeDocument(uri, int(params.TextDocument.Version), text)
		return nil
	})
}

func handleDidClose(ws DocumentManager, _ *slog.Logger) jrpc2.Handler {
	return handler.New(func(_ context.Context, params *protocol.DidCloseTextDocumentParams) error {
		ws.CloseDocument(params.TextDocument.URI)
		return nil
	})
}

func handleDidChangeWatchedFiles(ws DocumentManager, logger *slog.Logger) jrpc2.Handler {
	return handler.New(func(_ context.Context, params *protocol.DidChangeWatchedFilesParams) error {
		for _, change := range params.Changes {
			logger.Debug(
				"watched file changed",
				slog.String("uri", change.URI),
				slog.Int("type", int(change.Type)),
			)
			ws.FileChanged(change.URI, change.Type)
		}
		return nil
	})
}
