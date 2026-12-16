// Package lsp implements a Language Server Protocol server for YAMMM schema files.
package lsp

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/creachadair/jrpc2"
	"github.com/creachadair/jrpc2/handler"

	"github.com/simon-lentz/yammm/internal/lsp/docstate"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/workspace"
)

const serverName = "yammm"

type Config struct {
	// ModuleRoot is the module root imports resolve against. When it is empty, the root is the directory of
	// the nearest ancestor holding a yammm.mod marker, then the file's own directory.
	ModuleRoot string

	// Version is the server version reported to the client. Empty means "dev".
	Version string

	// DebounceDelay is the delay between a document change and its analysis. Zero or negative means 150ms.
	DebounceDelay time.Duration
}

// ApplyDefaults sets an empty Version to "dev" and makes a relative ModuleRoot absolute against the working
// directory. Each analysis judges the root, so a root the loader refuses is a diagnostic on each document and
// never a failed start.
func (c *Config) ApplyDefaults() {
	if c.Version == "" {
		c.Version = "dev"
	}
	if c.ModuleRoot != "" {
		// Without a working directory the root stays as typed, and each analysis reports what the loader
		// makes of it.
		if abs, err := filepath.Abs(c.ModuleRoot); err == nil {
			c.ModuleRoot = abs
		}
	}
}

// Resolver is the read-only view of the workspace that the feature handlers take.
type Resolver interface {
	ResolveUnit(ctx context.Context, uri string, line, char int) *workspace.Unit
	ResolveAllUnits(ctx context.Context, uri string) []workspace.Unit
	GetDocumentSnapshot(uri string) *docstate.Snapshot
}

// DocumentManager is the view of the workspace that the document and file-watch handlers take.
type DocumentManager interface {
	OpenDocument(uri string, version int, text string)
	OpenMarkdownDocument(uri string, version int, text string)
	ChangeDocument(uri string, version int, text string)
	CloseDocument(uri string)
	FileChanged(uri string, changeType protocol.UInteger)
}

// Server is the YAMMM language server.
type Server struct {
	logger    *slog.Logger
	config    Config
	mux       handler.Map
	workspace *workspace.Workspace

	// RunStdio and Close run on different goroutines, so inputMu guards input and closed.
	inputMu sync.Mutex
	input   *stoppableChannel
	closed  bool

	// registerFormatting is set by initialize and read by initialized, which run on different goroutines.
	registerFormatting atomic.Bool

	closeOnce sync.Once
}

// NewServer creates a language server. A nil logger means [slog.Default].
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
		"initialize":  handler.New(s.initialize),
		"initialized": handler.New(s.initialized),
		"shutdown":    handler.New(s.shutdown),
		"$/setTrace":  handler.New(s.setTrace),

		"textDocument/completion":     handleCompletion(s.workspace, s.logger),
		"textDocument/hover":          handleHover(s.workspace),
		"textDocument/definition":     handleDefinition(s.workspace, s.logger),
		"textDocument/documentSymbol": handleDocumentSymbol(s.workspace, s.logger),
		"textDocument/formatting":     handleFormatting(s.workspace, s.logger),

		"textDocument/didOpen":   handleDidOpen(s.workspace, s.logger),
		"textDocument/didChange": handleDidChange(s.workspace, s.logger),
		"textDocument/didClose":  handleDidClose(s.workspace, s.logger),

		"workspace/didChangeWatchedFiles": handleDidChangeWatchedFiles(s.workspace, s.logger),
	}

	for method, h := range s.mux {
		s.mux[method] = s.withMiddleware(method, h)
	}

	return s
}

// RunStdio runs the server on stdin and stdout until the session ends, by the package doc's Lifecycle. It then waits at most five seconds for the answers it owes,
// and returns nil, [ErrExitWithoutShutdown], or the fault that ended the session: the framing's, or a handler's
// panic. A call after Close reads nothing.
func (s *Server) RunStdio() error {
	return s.run(os.Stdin, os.Stdout)
}

func (s *Server) run(r io.Reader, w io.WriteCloser) error {
	srv := jrpc2.NewServer(everyMethod(s.mux), &jrpc2.ServerOptions{
		AllowPush:      true, // for server-to-client notifications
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
		// jrpc2 holds its lock while a write to a client that stopped reading blocks, so its own end may
		// never come.
		s.logger.Warn("the client did not take the server's output within the bound")
		return sessionResult(input, nil)
	}
}

// sessionResult prefers the input's own fault to jrpc2's view of it: once the bound passed, jrpc2 may not yet
// have read the fault.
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

// Close cancels every analysis, waits at most three seconds for the scheduled and the requested analyses that
// run, and ends the input, so [Server.RunStdio] returns once the requests already taken are answered or its
// bound passes. A read of the input in progress goes on until the input delivers or ends, and what it takes is
// dropped. Close always returns nil, and a second call does nothing.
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

const slowRequestThreshold = 500 * time.Millisecond

// errHandlerPanicked ends a session in which a handler panicked: the panic may have left the workspace's state
// or locks broken.
var errHandlerPanicked = errors.New("a request handler panicked")

// withMiddleware runs h under a context the session gate cancels, answers a request cancelled before or while
// it ran with RequestCancelled, and logs each call. A panic is answered InternalError and ends the session.
func (s *Server) withMiddleware(method string, h jrpc2.Handler) jrpc2.Handler {
	return func(ctx context.Context, req *jrpc2.Request) (result any, err error) {
		start := time.Now()
		gate := s.gate()
		defer func() {
			if p := recover(); p != nil {
				s.logger.Error("request handler panicked", slog.String("method", method),
					slog.Any("panic", p), slog.String("stack", string(debug.Stack())))
				result, err = nil, &jrpc2.Error{Code: jrpc2.InternalError, Message: jrpc2.InternalError.String()}
				if gate != nil {
					gate.fail(errHandlerPanicked)
				}
			}
		}()
		if id := req.ID(); id != "" && gate != nil {
			var cancel context.CancelFunc
			ctx, cancel = context.WithCancel(ctx)
			defer cancel()
			if !gate.startHandler(id, cancel) {
				return nil, errRequestCancelled()
			}
			defer func() {
				if gate.endHandler(id) {
					result, err = nil, errRequestCancelled()
				}
			}()
		}
		result, err = h(ctx, req)
		elapsed := time.Since(start)

		level := slog.LevelDebug
		if err != nil && !errors.Is(err, context.Canceled) {
			level = slog.LevelWarn
		} else if err == nil && elapsed > slowRequestThreshold {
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

func errRequestCancelled() error {
	return &jrpc2.Error{Code: requestCancelledCode, Message: "request cancelled"}
}

// gate returns the session gate of the session that runs, or nil.
func (s *Server) gate() *stoppableChannel {
	s.inputMu.Lock()
	defer s.inputMu.Unlock()
	return s.input
}

// everyMethod gives a method outside the map a handler that answers MethodNotFound, as jrpc2 does. jrpc2
// frees a request's ID only once a handler ran, so the session gate's open set holds every ID jrpc2 holds.
type everyMethod handler.Map

func (m everyMethod) Assign(ctx context.Context, method string) jrpc2.Handler {
	if h := handler.Map(m).Assign(ctx, method); h != nil {
		return h
	}
	return noSuchMethod
}

func noSuchMethod(_ context.Context, req *jrpc2.Request) (any, error) {
	return nil, (&jrpc2.Error{Code: jrpc2.MethodNotFound, Message: jrpc2.MethodNotFound.String()}).WithData(req.Method()) //nolint:wrapcheck // jrpc2 sends this error's own code and data
}

func (s *Server) initialize(_ context.Context, params *protocol.InitializeParams) (any, error) {
	s.logger.Info(
		"initialize request received",
		slog.String("client_name", clientName(params)),
		slog.String("root_uri", rootURI(params)),
	)

	s.logClientCapabilities(params.Capabilities)

	dynamic := formattingIsDynamic(params.Capabilities)
	s.registerFormatting.Store(dynamic)

	syncKind := protocol.TextDocumentSyncKindFull
	capabilities := protocol.ServerCapabilities{
		TextDocumentSync: &protocol.TextDocumentSyncOptions{
			OpenClose: new(true),
			Change:    &syncKind,
		},
		CompletionProvider: &protocol.CompletionOptions{
			TriggerCharacters: []string{".", " "},
		},
		HoverProvider:          true,
		DefinitionProvider:     true,
		DocumentSymbolProvider: true,
	}
	if !dynamic {
		capabilities.DocumentFormattingProvider = true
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

func (s *Server) initialized(ctx context.Context, _ *protocol.InitializedParams) error {
	s.logger.Info("server initialized")
	if s.registerFormatting.Load() {
		// jrpc2 dispatches no later message while a notification's handler runs, and the client answers when
		// it will. The call ends with its answer or with the session.
		go s.registerYammmFormatting(ctx)
	}
	return nil
}

// registerYammmFormatting registers formatting for yammm documents alone. A static capability covers every
// document the client sends, Markdown included.
func (s *Server) registerYammmFormatting(ctx context.Context) {
	params := protocol.RegistrationParams{Registrations: []protocol.Registration{{
		ID:     "textDocument/formatting",
		Method: "textDocument/formatting",
		RegisterOptions: protocol.TextDocumentRegistrationOptions{
			DocumentSelector: []protocol.DocumentFilter{{Language: "yammm", Scheme: "file"}},
		},
	}}}
	if _, err := jrpc2.ServerFromContext(ctx).Callback(ctx, "client/registerCapability", params); err != nil {
		s.logger.Warn("formatting was not registered", slog.Any("error", err))
	}
}

// formattingIsDynamic reports whether the client registers formatting dynamically.
func formattingIsDynamic(caps protocol.ClientCapabilities) bool {
	f := caps.TextDocument
	return f != nil && f.Formatting != nil && f.Formatting.DynamicRegistration != nil && *f.Formatting.DynamicRegistration
}

func (s *Server) shutdown(_ context.Context) (any, error) {
	s.logger.Info("shutdown request received")
	return nil, nil //nolint:nilnil // LSP shutdown response is always null
}

// setTrace takes the client's $/setTrace, which it sends at every configuration change. The server writes no
// trace.
func (s *Server) setTrace(_ context.Context, params *protocol.SetTraceParams) error {
	s.logger.Debug("setTrace", slog.String("value", params.Value))
	return nil
}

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
