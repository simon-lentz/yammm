package workspace

import (
	"github.com/simon-lentz/yammm/internal/lsp/internal/protocol"

	"github.com/simon-lentz/yammm/internal/lsp/internal/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/internal/docstate"
)

// uriMapper tracks the URIs each entry's analysis published diagnostics under. Callers must hold Workspace.mu
// around every method.
type uriMapper struct {
	// publishedByEntry maps an entry URI to the URIs it published under. One entry's analysis must not clear
	// what another published.
	publishedByEntry map[string]map[string]struct{}
}

// computePublicationPlan records entryURI's publication. It returns the diagnostics by URI, the URIs entryURI
// published under before and no longer does, and the version of each that is open.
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

// clearEntryPublications forgets the URIs entryURI published under and returns them.
func (m *uriMapper) clearEntryPublications(entryURI string) map[string]struct{} {
	published := m.publishedByEntry[entryURI]
	delete(m.publishedByEntry, entryURI)
	return published
}

func (m *uriMapper) uriStillPublishedByOthers(pubURI string) bool {
	for _, otherPubs := range m.publishedByEntry {
		if _, ok := otherPubs[pubURI]; ok {
			return true
		}
	}
	return false
}

func (m *uriMapper) publishes(entryURI, pubURI string) bool {
	_, ok := m.publishedByEntry[entryURI][pubURI]
	return ok
}
