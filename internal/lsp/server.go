// Package lsp implements a Language Server Protocol server for YAMMM schema files.
package lsp

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/creachadair/jrpc2"
	"github.com/creachadair/jrpc2/handler"

	"github.com/simon-lentz/yammm/internal/lsp/internal/docstate"
	"github.com/simon-lentz/yammm/internal/lsp/internal/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/internal/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/internal/workspace"
)

const serverName = "yammm-lsp"

// Config holds the server configuration.
type Config struct {
	// ModuleRoot overrides the computed module root for import resolution.
	// What it overrides, in order: the directory of the nearest ancestor
	// holding a yammm.mod marker, then the editor workspace folder containing
	// the file, then the file's own directory.
	ModuleRoot string

	// Version is the server version reported during LSP initialization.
	// Injected from -ldflags at build time. Falls back to "dev" when empty.
	Version string

	// DebounceDelay is the delay between a document change and the analysis
	// it triggers. Zero or negative means the workspace default
	// (150ms). Tests use a small value to make temporal behavior
	// deterministic.
	DebounceDelay time.Duration
}

// ApplyDefaults sets Version to "dev" when it is empty, and makes a relative
// ModuleRoot absolute against the working directory at start, as the CLI does.
// It judges nothing else of the root: each analysis judges it as the loader
// does, so a root the loader refuses is a diagnostic on each document and
// never a failed start.
func (c *Config) ApplyDefaults() {
	if c.Version == "" {
		c.Version = "dev"
	}
	if c.ModuleRoot != "" {
		// A working directory that cannot be read leaves the root as typed,
		// and each analysis reports what the loader makes of it.
		if abs, err := filepath.Abs(c.ModuleRoot); err == nil {
			c.ModuleRoot = abs
		}
	}
}

// Resolver is consumed by feature handlers (hover, completion, definition, symbols, formatting).
// It provides read-only access to workspace state for resolving analysis units.
type Resolver interface {
	ResolveUnit(uri string, line, char int, snapshotRequired bool) *workspace.Unit
	ResolveAllUnits(uri string) []workspace.Unit
	GetDocumentSnapshot(uri string) *docstate.Snapshot
}

// DocumentManager is consumed by sync/workspace handlers (didOpen, didChange, didClose, etc.).
// It provides mutating access to workspace state for document lifecycle management.
type DocumentManager interface {
	OpenDocument(uri string, version int, text string)
	ChangeDocument(uri string, version int, text string)
	CloseDocument(uri string)
	FileChanged(uri string, changeType protocol.UInteger)
	AddRoot(uri string)
	RemoveRoot(uri string)
	ReanalyzeOpenDocuments()
}

// Server is the YAMMM language server. It handles both standalone .yammm
// files and YAMMM code blocks embedded in Markdown documents (.md, .markdown).
type Server struct {
	logger    *slog.Logger
	config    Config
	mux       handler.Map
	workspace *workspace.Workspace

	// inputMu guards input and closed, since RunStdio and Close run on different
	// goroutines.
	inputMu sync.Mutex
	input   *stoppableChannel
	closed  bool

	// traceValue stores the current trace level (replaces protocol.SetTraceValue global).
	// Accessed atomically because jrpc2 may dispatch setTrace and shutdown on different goroutines.
	traceValue atomic.Value // stores protocol.TraceValue (string)

	// closeOnce ensures Close is idempotent
	closeOnce sync.Once
}

// NewServer creates a new YAMMM language server.
// If logger is nil, slog.Default() is used.
func NewServer(logger *slog.Logger, cfg Config) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{
		logger: logger.With(slog.String("component", "server")),
		config: cfg,
		workspace: workspace.NewWorkspace(logger, workspace.Config{
			ModuleRoot:    cfg.ModuleRoot,
			DebounceDelay: cfg.DebounceDelay,
		}),
	}

	s.mux = handler.Map{
		// Lifecycle — stay as methods (mutate Server state)
		"initialize":      s.retryOnError(handler.New(s.initialize)),
		"initialized":     handler.New(s.initialized),
		"shutdown":        handler.New(s.shutdown),
		"$/setTrace":      handler.New(s.setTrace),
		"$/cancelRequest": handler.New(s.cancelRequest),

		// Features — accept Resolver (read-only workspace access)
		"textDocument/completion":     handleCompletion(s.workspace, s.logger),
		"textDocument/hover":          handleHover(s.workspace, s.logger),
		"textDocument/definition":     handleDefinition(s.workspace, s.logger),
		"textDocument/documentSymbol": handleDocumentSymbol(s.workspace, s.logger),
		"textDocument/formatting":     handleFormatting(s.workspace, s.logger),

		// Document sync — accept DocumentManager (mutating workspace access)
		"textDocument/didOpen":   handleDidOpen(s.workspace, s.logger),
		"textDocument/didChange": handleDidChange(s.workspace, s.logger),
		"textDocument/didClose":  handleDidClose(s.workspace, s.logger),

		// Workspace
		"workspace/didChangeWatchedFiles":     handleDidChangeWatchedFiles(s.workspace, s.logger),
		"workspace/didChangeWorkspaceFolders": handleDidChangeWorkspaceFolders(s.workspace, s.logger),
	}

	// Apply middleware to all handlers for latency-based log escalation.
	for method, h := range s.mux {
		s.mux[method] = s.withMiddleware(method, h)
	}

	return s
}

// RunStdio runs the server on stdin and stdout until the input ends: at the
// client's exit, at the end of stdin, at a framing fault or at [Server.Close].
// It then waits at most five seconds for the answers it owes, and returns nil,
// [ErrExitWithoutShutdown], or the framing fault. A call after Close reads nothing.
func (s *Server) RunStdio() error {
	return s.run(os.Stdin, os.Stdout)
}

func (s *Server) run(r io.Reader, w io.WriteCloser) error {
	srv := jrpc2.NewServer(everyMethod(s.mux), &jrpc2.ServerOptions{
		AllowPush:      true, // required for server-to-client notifications
		DisableBuiltin: true, // so every method, rpc.* included, reaches everyMethod
	})
	s.workspace.SetNotifier(func(method string, params any) {
		_ = srv.Notify(context.Background(), method, params) //nolint:errcheck // best-effort notification
	})

	s.inputMu.Lock()
	if s.closed {
		s.inputMu.Unlock()
		return nil
	}
	s.input = newStoppableChannel(newFraming(r, w), s.logger)
	input := s.input
	s.inputMu.Unlock()

	srv.Start(input)
	waited := make(chan error, 1)
	go func() { waited <- srv.Wait() }()
	select {
	case err := <-waited:
		return sessionResult(input, err)
	case <-input.ended:
	}
	select {
	case err := <-waited:
		return sessionResult(input, err)
	case <-input.expired:
		// jrpc2 holds its lock while a write to a client that stopped reading
		// blocks, so its own end may never come.
		s.logger.Warn("the client did not take the server's output within the bound")
		return sessionResult(input, nil)
	}
}

// sessionResult prefers the input's own fault to jrpc2's view of it: once the bound
// passed, jrpc2 may not yet have read the fault.
func sessionResult(input *stoppableChannel, err error) error {
	if end := input.inputErr(); end != nil {
		return end
	}
	if err != nil {
		return err
	}
	if input.exitedWithoutShutdown() {
		return ErrExitWithoutShutdown
	}
	return nil
}

// Close performs an ordered shutdown:
//  1. workspace.Shutdown():
//     a. set stopping flag — refuse new analysis goroutines
//     b. bgCancel() — cancel in-flight analysis contexts
//     c. stop pending debounce timers
//     d. wg.Wait() with 3s timeout — wait for tracked goroutines
//  2. end the input: nothing more reaches a handler, and [Server.RunStdio]
//     returns once the requests already taken are answered, or after its bound
//
// Close is idempotent and returns nil unconditionally. It takes no lock a write
// holds, so a client that stopped reading holds it no longer than the wait above.
func (s *Server) Close() error {
	s.closeOnce.Do(func() {
		s.logger.Info("initiating shutdown")
		s.workspace.Shutdown()

		s.inputMu.Lock()
		defer s.inputMu.Unlock()
		s.closed = true
		if s.input != nil {
			s.input.stop()
		}
	})
	return nil
}

// slowRequestThreshold is the latency above which requests are logged at warn level.
const slowRequestThreshold = 500 * time.Millisecond

// withMiddleware wraps a jrpc2.Handler with timing and latency-based log escalation.
// Requests that error or exceed slowRequestThreshold are logged at warn level;
// all others are logged at debug level.
func (s *Server) withMiddleware(method string, h jrpc2.Handler) jrpc2.Handler {
	return func(ctx context.Context, req *jrpc2.Request) (any, error) {
		start := time.Now()
		result, err := h(ctx, req)
		elapsed := time.Since(start)

		level := slog.LevelDebug
		if err != nil {
			if errors.Is(err, context.Canceled) {
				level = slog.LevelDebug // cancellation is normal (editor closed, new edit)
			} else {
				level = slog.LevelWarn
			}
		} else if elapsed > slowRequestThreshold {
			level = slog.LevelWarn
		}
		s.logger.Log(
			ctx, level, "request completed",
			slog.String("method", method),
			slog.Duration("elapsed", elapsed),
			slog.Any("error", err),
		)
		return result, err
	}
}

// everyMethod assigns each method its handler in the map, and any other method
// a handler that answers MethodNotFound as jrpc2 does. jrpc2 frees a request's ID
// only once a handler ran, so with every method assigned it frees each ID it
// answers, and the session gate's open set holds every ID jrpc2 holds.
type everyMethod handler.Map

func (m everyMethod) Assign(ctx context.Context, method string) jrpc2.Handler {
	if h := handler.Map(m).Assign(ctx, method); h != nil {
		return h
	}
	return noSuchMethod
}

func noSuchMethod(_ context.Context, req *jrpc2.Request) (any, error) {
	return nil, (&jrpc2.Error{Code: jrpc2.MethodNotFound, Message: jrpc2.MethodNotFound.String()}).WithData(req.Method())
}

// retryOnError returns the session gate to uninitialized when initialize's
// handler fails, before jrpc2 writes the answer. The gate forwards initialize as
// a request under an ID no other message holds, so jrpc2 fails it without its
// handler only at the server's stop, when no message follows.
func (s *Server) retryOnError(h jrpc2.Handler) jrpc2.Handler {
	return func(ctx context.Context, req *jrpc2.Request) (any, error) {
		result, err := h(ctx, req)
		if err != nil {
			s.inputMu.Lock()
			input := s.input
			s.inputMu.Unlock()
			if input != nil {
				input.initializeFailed()
			}
		}
		return result, err
	}
}

// initialize handles the initialize request.
func (s *Server) initialize(_ context.Context, params *protocol.InitializeParams) (any, error) {
	s.logger.Info(
		"initialize request received",
		slog.String("client_name", clientName(params)),
		slog.String("root_uri", rootURI(params)),
	)

	// Log client capabilities summary
	s.logClientCapabilities(params.Capabilities)

	// Extract workspace folders
	switch {
	case params.WorkspaceFolders != nil:
		for _, folder := range params.WorkspaceFolders {
			s.workspace.AddRoot(folder.URI)
			s.logger.Debug("workspace folder", slog.String("uri", folder.URI))
		}
	case params.RootURI != nil:
		s.workspace.AddRoot(*params.RootURI)
	case params.RootPath != nil:
		s.workspace.AddRoot(lsputil.PathToURI(*params.RootPath))
	}

	// Build capabilities manually (replaces CreateServerCapabilities)
	syncKind := protocol.TextDocumentSyncKindFull
	capabilities := protocol.ServerCapabilities{
		TextDocumentSync: &protocol.TextDocumentSyncOptions{
			OpenClose: new(true),
			Change:    &syncKind,
		},
		CompletionProvider: &protocol.CompletionOptions{
			TriggerCharacters: []string{".", " "},
		},
		HoverProvider:              true,
		DefinitionProvider:         true,
		DocumentSymbolProvider:     true,
		DocumentFormattingProvider: true,
		Workspace: &protocol.ServerCapabilitiesWorkspace{
			WorkspaceFolders: &protocol.WorkspaceFoldersServerCapabilities{
				Supported:           new(true),
				ChangeNotifications: &protocol.BoolOrString{Value: true},
			},
		},
	}

	version := s.config.Version
	return protocol.InitializeResult{
		Capabilities: capabilities,
		ServerInfo: &protocol.InitializeResultServerInfo{
			Name:    serverName,
			Version: &version,
		},
	}, nil
}

// initialized handles the initialized notification.
func (s *Server) initialized(_ context.Context, _ *protocol.InitializedParams) error {
	s.logger.Info("server initialized")
	return nil
}

// shutdown handles the shutdown request.
func (s *Server) shutdown(_ context.Context) (any, error) {
	s.logger.Info("shutdown request received")
	s.traceValue.Store(protocol.TraceValueOff)
	return nil, nil //nolint:nilnil // LSP shutdown response is always null
}

// setTrace handles the $/setTrace notification.
func (s *Server) setTrace(_ context.Context, params *protocol.SetTraceParams) error {
	s.logger.Debug("setTrace", slog.String("value", params.Value))
	s.traceValue.Store(params.Value)
	return nil
}

// cancelRequest handles the $/cancelRequest notification.
// NOTE: jrpc2 handles request cancellation natively. This handler exists only
// for logging; we do not need to perform any cancellation ourselves.
func (s *Server) cancelRequest(_ context.Context, params *protocol.CancelParams) error {
	s.logger.Debug("cancelRequest", slog.Any("id", params.ID))
	return nil
}

// Helper functions

func clientName(params *protocol.InitializeParams) string {
	if params.ClientInfo != nil {
		if params.ClientInfo.Version != nil {
			return params.ClientInfo.Name + " " + *params.ClientInfo.Version
		}
		return params.ClientInfo.Name
	}
	return "unknown"
}

func rootURI(params *protocol.InitializeParams) string {
	if params.RootURI != nil {
		return *params.RootURI
	}
	return ""
}

func (s *Server) logClientCapabilities(caps protocol.ClientCapabilities) {
	var features []string

	if caps.TextDocument != nil {
		if caps.TextDocument.Completion != nil {
			features = append(features, "completion")
			if caps.TextDocument.Completion.CompletionItem != nil {
				if caps.TextDocument.Completion.CompletionItem.SnippetSupport != nil &&
					*caps.TextDocument.Completion.CompletionItem.SnippetSupport {
					features = append(features, "snippets")
				}
			}
		}
		if caps.TextDocument.Hover != nil {
			features = append(features, "hover")
			if caps.TextDocument.Hover.ContentFormat != nil &&
				slices.Contains(caps.TextDocument.Hover.ContentFormat, protocol.MarkupKindMarkdown) {
				features = append(features, "hover-markdown")
			}
		}
		if caps.TextDocument.Definition != nil {
			features = append(features, "definition")
		}
		if caps.TextDocument.DocumentSymbol != nil {
			features = append(features, "document-symbol")
		}
		if caps.TextDocument.Formatting != nil {
			features = append(features, "formatting")
		}
	}

	s.logger.Info("client capabilities", slog.Any("features", features))
}
