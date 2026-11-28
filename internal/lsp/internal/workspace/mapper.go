package workspace

import (
	"github.com/simon-lentz/yammm/internal/lsp/internal/protocol"

	"github.com/simon-lentz/yammm/internal/lsp/internal/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/internal/docstate"
)

// uriMapper tracks which URIs each entry's analysis published diagnostics
// under. An analysis writes each diagnostic's URI itself: the client's own for
// an open document, so no URI is derived here.
//
// All fields are protected by Workspace.mu (external lock).
// Callers must hold Workspace.mu before calling any method.
type uriMapper struct {
	// Previously published diagnostics URIs, keyed by entry URI.
	// This per-entry tracking ensures that analyzing one entry doesn't
	// clear diagnostics published by a different entry file.
	publishedByEntry map[string]map[string]struct{}
}

// computePublicationPlan computes the publication plan for diagnostics.
// It returns the diagnostics grouped by URI, the list of stale URIs that need
// to be cleared, and document versions.
//
// Must be called with Workspace.mu held.
func (m *uriMapper) computePublicationPlan(entryURI string, snapshot *analysis.Snapshot, open map[string]*docstate.Document) (diagsByURI map[string][]protocol.Diagnostic, staleURIs []string, versionsByURI map[string]*protocol.Integer) {
	currentURIs := make(map[string]struct{})
	diagsByURI = make(map[string][]protocol.Diagnostic)
	for _, lspDiag := range snapshot.LSPDiagnostics {
		diagsByURI[lspDiag.URI] = append(diagsByURI[lspDiag.URI], lspDiag.Diagnostic)
		currentURIs[lspDiag.URI] = struct{}{}
	}

	previousURIs := m.publishedByEntry[entryURI]
	staleURIs = make([]string, 0)
	for uri := range previousURIs {
		if _, ok := currentURIs[uri]; !ok {
			staleURIs = append(staleURIs, uri)
		}
	}

	m.publishedByEntry[entryURI] = currentURIs

	versionsByURI = make(map[string]*protocol.Integer)
	for uri := range diagsByURI {
		if doc, ok := open[uri]; ok {
			v := protocol.Integer(doc.Version) //nolint:gosec // LSP version fits int32
			versionsByURI[uri] = &v
		}
	}
	for _, uri := range staleURIs {
		if doc, ok := open[uri]; ok {
			v := protocol.Integer(doc.Version) //nolint:gosec // LSP version fits int32
			versionsByURI[uri] = &v
		}
	}

	return diagsByURI, staleURIs, versionsByURI
}

// clearEntryPublications removes and returns the set of URIs published by the
// given entry. Used during documentClosed to determine what diagnostics to clear.
//
// Must be called with Workspace.mu held.
func (m *uriMapper) clearEntryPublications(entryURI string) map[string]struct{} {
	published := m.publishedByEntry[entryURI]
	delete(m.publishedByEntry, entryURI)
	return published
}

// uriStillPublishedByOthers checks if any other entry still publishes diagnostics
// to the given URI. Used during documentClosed to avoid clearing diagnostics that
// are still relevant from another entry's analysis.
//
// Must be called with Workspace.mu held.
func (m *uriMapper) uriStillPublishedByOthers(pubURI string) bool {
	for _, otherPubs := range m.publishedByEntry {
		if _, ok := otherPubs[pubURI]; ok {
			return true
		}
	}
	return false
}

// publishes reports whether entryURI's last analysis published under pubURI.
//
// Must be called with Workspace.mu held.
func (m *uriMapper) publishes(entryURI, pubURI string) bool {
	_, ok := m.publishedByEntry[entryURI][pubURI]
	return ok
}
