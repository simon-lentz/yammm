package lsp

import (
	"io"

	"github.com/creachadair/jrpc2"

	"github.com/simon-lentz/yammm/internal/lsp/workspace"
)

// FormattingHandler is [handleFormatting] with the formatter as a parameter.
var FormattingHandler = formattingHandler

// Run is [Server.RunStdio] over r and w.
func (s *Server) Run(r io.Reader, w io.WriteCloser) error { return s.run(r, w) }

// Handle serves method with h, wrapped as the server wraps each of its handlers.
func (s *Server) Handle(method string, h jrpc2.Handler) { s.mux[method] = s.withMiddleware(method, h) }

// Workspace returns the workspace.
func (s *Server) Workspace() *workspace.Workspace { return s.workspace }
