package testutil

import (
	"log/slog"
	"slices"
	"sync"

	"github.com/simon-lentz/yammm/internal/lsp/internal/protocol"
)

// NotificationCollector records LSP notifications. It is safe for concurrent use, and its zero value is
// ready.
type NotificationCollector struct {
	mu      sync.Mutex
	entries []NotificationEntry
}

type NotificationEntry struct {
	Method string
	Params any
}

// Notify records a notification. Pass it as the server's notify callback.
func (c *NotificationCollector) Notify(method string, params any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = append(c.entries, NotificationEntry{Method: method, Params: params})
}

// DiagnosticsFor returns the diagnostics last published for uri, or nil if none were.
func (c *NotificationCollector) DiagnosticsFor(uri string) []protocol.Diagnostic {
	c.mu.Lock()
	defer c.mu.Unlock()

	for _, e := range slices.Backward(c.entries) {
		if e.Method != protocol.ServerTextDocumentPublishDiagnostics {
			continue
		}
		p, ok := e.Params.(protocol.PublishDiagnosticsParams)
		if ok && p.URI == uri {
			return p.Diagnostics
		}
	}
	return nil
}

// URIs returns every URI diagnostics were published under, in the order of its first publication.
func (c *NotificationCollector) URIs() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var uris []string
	for _, e := range c.entries {
		if p, ok := e.Params.(protocol.PublishDiagnosticsParams); ok && !slices.Contains(uris, p.URI) {
			uris = append(uris, p.URI)
		}
	}
	return uris
}

// Entries returns a copy of the captured notifications.
func (c *NotificationCollector) Entries() []NotificationEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]NotificationEntry, len(c.entries))
	copy(out, c.entries)
	return out
}

func DiscardLogger() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}
