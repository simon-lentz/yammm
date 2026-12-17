package lsp

import (
	"github.com/creachadair/jrpc2"
	"github.com/creachadair/jrpc2/handler"
	"github.com/simon-lentz/yammm/internal/lsp/workspace"
)

// Mux returns the handler map.
func (s *Server) Mux() handler.Map { return s.mux }

// Handle serves method with h, wrapped as the server wraps each of its handlers.
func (s *Server) Handle(method string, h jrpc2.Handler) { s.mux[method] = s.withMiddleware(method, h) }

// Workspace returns the workspace.
func (s *Server) Workspace() *workspace.Workspace { return s.workspace }
