// Package testutil provides integration testing utilities for the yammm language server.
package testutil

import (
	"path/filepath"
	"testing"

	"github.com/creachadair/jrpc2"
	"github.com/creachadair/jrpc2/handler"
	jrpc2server "github.com/creachadair/jrpc2/server"

	"github.com/simon-lentz/yammm/internal/lsp/internal/protocol"

	"github.com/simon-lentz/yammm/internal/lsp/internal/lsputil"
)

func PathToURI(path string) string {
	return lsputil.PathToURI(path)
}

// Harness is a JSON-RPC client connected to an in-process server by an in-memory pipe.
type Harness struct {
	t      *testing.T
	local  jrpc2server.Local
	client *jrpc2.Client

	// Root is the test workspace's directory.
	Root string

	notifications NotificationCollector
}

func NewHarness(t *testing.T, mux handler.Map, root string) *Harness {
	t.Helper()

	h := &Harness{
		t:    t,
		Root: root,
	}

	opts := &jrpc2server.LocalOptions{
		Server: &jrpc2.ServerOptions{AllowPush: true},
		Client: &jrpc2.ClientOptions{
			OnNotify: func(req *jrpc2.Request) {
				if req.Method() == "textDocument/publishDiagnostics" {
					var params protocol.PublishDiagnosticsParams
					if err := req.UnmarshalParams(&params); err == nil {
						h.notifications.Notify(req.Method(), params)
					}
				}
			},
		},
	}

	h.local = jrpc2server.NewLocal(mux, opts)
	h.client = h.local.Client

	return h
}

// Initialize performs the initialization handshake, naming h.Root as the client's one workspace folder.
func (h *Harness) Initialize() error {
	h.t.Helper()

	rootURI := PathToURI(h.Root)
	workspaceFolders := []protocol.WorkspaceFolder{{URI: rootURI, Name: filepath.Base(h.Root)}}

	params := &protocol.InitializeParams{
		RootURI:          &rootURI,
		WorkspaceFolders: workspaceFolders,
		Capabilities: protocol.ClientCapabilities{
			TextDocument: &protocol.TextDocumentClientCapabilities{
				Synchronization: &protocol.TextDocumentSyncClientCapabilities{},
				Hover:           &protocol.HoverClientCapabilities{},
				Completion:      &protocol.CompletionClientCapabilities{},
				Definition:      &protocol.DefinitionClientCapabilities{},
				DocumentSymbol:  &protocol.DocumentSymbolClientCapabilities{},
				Formatting:      &protocol.DocumentFormattingClientCapabilities{},
			},
		},
	}

	ctx := h.t.Context()
	var result protocol.InitializeResult
	if err := h.client.CallResult(ctx, "initialize", params, &result); err != nil {
		return err //nolint:wrapcheck // test utility
	}

	return h.client.Notify(ctx, "initialized", &protocol.InitializedParams{}) //nolint:wrapcheck // test utility
}

func (h *Harness) OpenDocument(path, content string) error {
	h.t.Helper()

	absPath := path
	if !filepath.IsAbs(path) {
		absPath = filepath.Join(h.Root, path)
	}

	uri := PathToURI(absPath)
	ctx := h.t.Context()
	return h.client.Notify(ctx, "textDocument/didOpen", &protocol.DidOpenTextDocumentParams{ //nolint:wrapcheck // test utility
		TextDocument: protocol.TextDocumentItem{
			URI:        uri,
			LanguageID: "yammm",
			Version:    1,
			Text:       content,
		},
	})
}

// OpenMarkdownDocument is [Harness.OpenDocument] with the language ID "markdown". The server reads the URI's
// extension, not the language ID.
func (h *Harness) OpenMarkdownDocument(path, content string) error {
	h.t.Helper()

	absPath := path
	if !filepath.IsAbs(path) {
		absPath = filepath.Join(h.Root, path)
	}

	uri := PathToURI(absPath)
	ctx := h.t.Context()
	return h.client.Notify(ctx, "textDocument/didOpen", &protocol.DidOpenTextDocumentParams{ //nolint:wrapcheck // test utility
		TextDocument: protocol.TextDocumentItem{
			URI:        uri,
			LanguageID: "markdown",
			Version:    1,
			Text:       content,
		},
	})
}

func (h *Harness) ChangeDocument(path, content string, version int) error {
	h.t.Helper()

	absPath := path
	if !filepath.IsAbs(path) {
		absPath = filepath.Join(h.Root, path)
	}

	uri := PathToURI(absPath)
	ctx := h.t.Context()
	return h.client.Notify(ctx, "textDocument/didChange", &protocol.DidChangeTextDocumentParams{ //nolint:wrapcheck // test utility
		TextDocument: protocol.VersionedTextDocumentIdentifier{
			TextDocumentIdentifier: protocol.TextDocumentIdentifier{
				URI: uri,
			},
			Version: protocol.Integer(version), //nolint:gosec // test utility, version is always small
		},
		ContentChanges: []protocol.ContentChange{
			{Text: content},
		},
	})
}

func (h *Harness) CloseDocument(path string) error {
	h.t.Helper()

	absPath := path
	if !filepath.IsAbs(path) {
		absPath = filepath.Join(h.Root, path)
	}

	uri := PathToURI(absPath)
	ctx := h.t.Context()
	return h.client.Notify(ctx, "textDocument/didClose", &protocol.DidCloseTextDocumentParams{ //nolint:wrapcheck // test utility
		TextDocument: protocol.TextDocumentIdentifier{
			URI: uri,
		},
	})
}

// Hover returns the hover at the given position, or nil when the server answers null.
func (h *Harness) Hover(path string, line, char int) (*protocol.Hover, error) {
	h.t.Helper()

	absPath := path
	if !filepath.IsAbs(path) {
		absPath = filepath.Join(h.Root, path)
	}

	uri := PathToURI(absPath)
	ctx := h.t.Context()
	var result *protocol.Hover
	err := h.client.CallResult(ctx, "textDocument/hover", &protocol.HoverParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{
				URI: uri,
			},
			Position: protocol.Position{
				Line:      protocol.UInteger(line), //nolint:gosec // test utility, line is always small
				Character: protocol.UInteger(char), //nolint:gosec // test utility, char is always small
			},
		},
	}, &result)
	if err != nil {
		return nil, err //nolint:wrapcheck // test utility
	}
	return result, nil
}

// Definition returns the definition at the given position, or nil when the server answers null.
func (h *Harness) Definition(path string, line, char int) (*protocol.Location, error) {
	h.t.Helper()

	absPath := path
	if !filepath.IsAbs(path) {
		absPath = filepath.Join(h.Root, path)
	}

	uri := PathToURI(absPath)
	ctx := h.t.Context()
	var result *protocol.Location
	err := h.client.CallResult(ctx, "textDocument/definition", &protocol.DefinitionParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{
				URI: uri,
			},
			Position: protocol.Position{
				Line:      protocol.UInteger(line), //nolint:gosec // test utility, line is always small
				Character: protocol.UInteger(char), //nolint:gosec // test utility, char is always small
			},
		},
	}, &result)
	if err != nil {
		return nil, err //nolint:wrapcheck // test utility
	}
	return result, nil
}

// Completion returns the completion items at the given position, or nil when the server answers null.
func (h *Harness) Completion(path string, line, char int) ([]protocol.CompletionItem, error) {
	h.t.Helper()

	absPath := path
	if !filepath.IsAbs(path) {
		absPath = filepath.Join(h.Root, path)
	}

	uri := PathToURI(absPath)
	ctx := h.t.Context()
	var result []protocol.CompletionItem
	err := h.client.CallResult(ctx, "textDocument/completion", &protocol.CompletionParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{
				URI: uri,
			},
			Position: protocol.Position{
				Line:      protocol.UInteger(line), //nolint:gosec // test utility, line is always small
				Character: protocol.UInteger(char), //nolint:gosec // test utility, char is always small
			},
		},
	}, &result)
	if err != nil {
		return nil, err //nolint:wrapcheck // test utility
	}
	return result, nil
}

// DocumentSymbols returns the document's symbols, or nil when the server answers null.
func (h *Harness) DocumentSymbols(path string) ([]protocol.DocumentSymbol, error) {
	h.t.Helper()

	absPath := path
	if !filepath.IsAbs(path) {
		absPath = filepath.Join(h.Root, path)
	}

	uri := PathToURI(absPath)
	ctx := h.t.Context()
	var result []protocol.DocumentSymbol
	err := h.client.CallResult(ctx, "textDocument/documentSymbol", &protocol.DocumentSymbolParams{
		TextDocument: protocol.TextDocumentIdentifier{
			URI: uri,
		},
	}, &result)
	if err != nil {
		return nil, err //nolint:wrapcheck // test utility
	}
	return result, nil
}

func (h *Harness) Formatting(path string) ([]protocol.TextEdit, error) {
	h.t.Helper()

	absPath := path
	if !filepath.IsAbs(path) {
		absPath = filepath.Join(h.Root, path)
	}

	uri := PathToURI(absPath)
	ctx := h.t.Context()
	var result []protocol.TextEdit
	err := h.client.CallResult(ctx, "textDocument/formatting", &protocol.DocumentFormattingParams{
		TextDocument: protocol.TextDocumentIdentifier{
			URI: uri,
		},
		Options: protocol.FormattingOptions{
			"tabSize":      4,
			"insertSpaces": false,
		},
	}, &result)
	if err != nil {
		return nil, err //nolint:wrapcheck // test utility
	}
	return result, nil
}

// Sync waits until the server has processed every notification sent before it.
func (h *Harness) Sync() {
	h.t.Helper()
	ctx := h.t.Context()
	// A request is processed after the notifications sent before it.
	var result *protocol.Hover
	_ = h.client.CallResult(ctx, "textDocument/hover", &protocol.HoverParams{ //nolint:errcheck // sync barrier; result is intentionally discarded
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: "file:///nonexistent"},
			Position:     protocol.Position{Line: 0, Character: 0},
		},
	}, &result)
}

// Diagnostics returns the diagnostics last published for uri, or nil if none were.
func (h *Harness) Diagnostics(uri string) []protocol.Diagnostic {
	return h.notifications.DiagnosticsFor(uri)
}

// OpenDocumentRaw opens a document under the given URI and language ID.
func (h *Harness) OpenDocumentRaw(uri, languageID, content string) error {
	h.t.Helper()
	ctx := h.t.Context()
	return h.client.Notify(ctx, "textDocument/didOpen", &protocol.DidOpenTextDocumentParams{ //nolint:wrapcheck // test utility
		TextDocument: protocol.TextDocumentItem{
			URI:        uri,
			LanguageID: languageID,
			Version:    1,
			Text:       content,
		},
	})
}

func (h *Harness) JRPCServer() *jrpc2.Server {
	return h.local.Server
}

func (h *Harness) Close() {
	_ = h.local.Close()
}
