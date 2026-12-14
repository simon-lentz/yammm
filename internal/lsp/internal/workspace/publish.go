package workspace

import (
	"encoding/json"
	"hash/fnv"
	"sync"

	"github.com/simon-lentz/yammm/internal/lsp/internal/protocol"

	"github.com/simon-lentz/yammm/internal/lsp/internal/analysis"
)

// diagHashState has its own lock, since publishDiagnostics runs outside Workspace.mu.
type diagHashState struct {
	mu     sync.Mutex
	hashes map[string]uint64 // URI to the hash of its last published diagnostics
}

// publishSnapshotDiagnostics publishes a snapshot's diagnostics. It sends them with no lock held, since a
// send can block on the client.
func (w *Workspace) publishSnapshotDiagnostics(entryURI string, snapshot *analysis.Snapshot) {
	diagsByURI, staleURIs, versionsByURI := w.computePublicationPlan(entryURI, snapshot)

	for _, uri := range staleURIs {
		w.publishDiagnostics(uri, versionsByURI[uri], nil)
	}
	for uri, diags := range diagsByURI {
		w.publishDiagnostics(uri, versionsByURI[uri], diags)
	}
}

func (w *Workspace) computePublicationPlan(entryURI string, snapshot *analysis.Snapshot) (diagsByURI map[string][]protocol.Diagnostic, staleURIs []string, versionsByURI map[string]*protocol.Integer) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.mapper.computePublicationPlan(entryURI, snapshot, w.docs.Open)
}

// publishDiagnostics publishes uri's diagnostics unless they are those last published for it. The caller must
// not hold Workspace.mu, since a send can block on the client.
func (w *Workspace) publishDiagnostics(uri string, version *protocol.Integer, diagnostics []protocol.Diagnostic) {
	w.notifyMu.RLock()
	fn := w.notifyFn
	w.notifyMu.RUnlock()
	if fn == nil {
		return
	}

	if diagnostics == nil {
		diagnostics = []protocol.Diagnostic{}
	}

	if hash, ok := hashDiagnostics(diagnostics); ok {
		w.diagHash.mu.Lock()
		if prev, exists := w.diagHash.hashes[uri]; exists && prev == hash {
			w.diagHash.mu.Unlock()
			return
		}
		w.diagHash.hashes[uri] = hash
		w.diagHash.mu.Unlock()
	}

	fn(protocol.ServerTextDocumentPublishDiagnostics, protocol.PublishDiagnosticsParams{
		URI:         uri,
		Version:     version,
		Diagnostics: diagnostics,
	})
}

// clearDiagHash forgets uri's last publication, so a document opened again is published.
func (w *Workspace) clearDiagHash(uri string) {
	w.diagHash.mu.Lock()
	delete(w.diagHash.hashes, uri)
	w.diagHash.mu.Unlock()
}

// hashDiagnostics returns false when diags do not marshal.
func hashDiagnostics(diags []protocol.Diagnostic) (uint64, bool) {
	data, err := json.Marshal(diags)
	if err != nil {
		return 0, false
	}
	h := fnv.New64a()
	_, _ = h.Write(data)
	return h.Sum64(), true
}
