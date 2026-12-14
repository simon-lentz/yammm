package workspace

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"sync"
	"time"

	"github.com/simon-lentz/yammm/internal/lsp/internal/protocol"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/location"

	"github.com/simon-lentz/yammm/internal/lsp/internal/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/internal/docstate"
	"github.com/simon-lentz/yammm/internal/lsp/internal/lsperr"
	"github.com/simon-lentz/yammm/internal/lsp/internal/lsputil"
)

type Config struct {
	// ModuleRoot is the module root imports resolve against. When it is empty, the root is the directory of
	// the nearest ancestor holding a yammm.mod marker, then the file's own directory.
	ModuleRoot string

	// DebounceDelay is the delay between a document change and its analysis. Zero or negative means
	// [DefaultDebounceDelay].
	DebounceDelay time.Duration
}

// NotifyFunc sends an LSP notification to the client.
type NotifyFunc func(method string, params any)

// Workspace holds the open documents and their analyses. It is safe for concurrent use.
type Workspace struct {
	// mu guards docs, markdownDocs, snapshots, deps and mapper.
	mu sync.RWMutex

	logger *slog.Logger
	config Config

	// notifyFn is nil until SetNotifier, and diagnostics are dropped while it is.
	notifyMu sync.RWMutex
	notifyFn NotifyFunc

	docs docstate.Overlay

	markdownDocs map[string]*markdownDocument

	// snapshots holds the latest analysis of each entry URI.
	snapshots map[string]*analysis.Snapshot

	deps depGraph

	sched *analysisScheduler

	mapper uriMapper

	diagHash diagHashState
}

// NewWorkspace creates a workspace. A nil logger means [slog.Default].
func NewWorkspace(logger *slog.Logger, cfg Config) *Workspace {
	if logger == nil {
		logger = slog.Default()
	}

	// Each analysis judges the root.
	if cfg.ModuleRoot != "" {
		cfg.ModuleRoot = filepath.Clean(cfg.ModuleRoot)
	}

	bgCtx, bgCancel := context.WithCancel(context.Background())

	return &Workspace{
		logger:    logger.With(slog.String("component", "workspace")),
		config:    cfg,
		snapshots: make(map[string]*analysis.Snapshot),
		diagHash: diagHashState{
			hashes: make(map[string]uint64),
		},
		markdownDocs: make(map[string]*markdownDocument),
		deps: depGraph{
			importsByEntry: make(map[string]map[location.SourceID]struct{}),
			reverseDeps:    make(map[location.SourceID]map[string]struct{}),
		},
		sched: newAnalysisScheduler(logger, bgCtx, bgCancel, cfg.DebounceDelay),
		mapper: uriMapper{
			publishedByEntry: make(map[string]map[string]struct{}),
		},
	}
}

// SetNotifier sets the function that sends diagnostics to the client. nil drops them.
func (w *Workspace) SetNotifier(fn NotifyFunc) {
	w.notifyMu.Lock()
	w.notifyFn = fn
	w.notifyMu.Unlock()
}

// OpenDocument opens a document and analyses it before it returns. It ignores a URI that names neither a
// .yammm nor a markdown file.
func (w *Workspace) OpenDocument(uri string, version int, text string) {
	switch {
	case lsputil.IsYammmURI(uri):
		w.documentOpened(uri, version, text)
		w.analyzeAndPublish(w.sched.backgroundContext(), uri)
	case lsputil.IsMarkdownURI(uri):
		w.markdownDocumentOpened(uri, version, text)
		w.AnalyzeMarkdownAndPublish(w.sched.backgroundContext(), uri)
	default:
		w.logger.Debug("ignoring open for unsupported file type", slog.String("uri", uri))
	}
}

// ChangeDocument replaces a document's text and schedules its analysis. text is the whole document.
func (w *Workspace) ChangeDocument(uri string, version int, text string) {
	switch {
	case lsputil.IsYammmURI(uri):
		w.documentChanged(uri, version, text)
		w.scheduleAnalysis(uri)
	case lsputil.IsMarkdownURI(uri):
		w.markdownDocumentChanged(uri, version, text)
		w.scheduleMarkdownAnalysis(uri)
	default:
		w.logger.Debug("ignoring change for unsupported file type", slog.String("uri", uri))
	}
}

// CloseDocument forgets a document and clears the diagnostics no other document's analysis published.
func (w *Workspace) CloseDocument(uri string) {
	switch {
	case lsputil.IsYammmURI(uri):
		w.documentClosed(uri)
	case lsputil.IsMarkdownURI(uri):
		w.markdownDocumentClosed(uri)
	default:
		w.logger.Debug("ignoring close for unsupported file type", slog.String("uri", uri))
	}
}

// documentOpened opens a document under the URI the client sent. A path the resolver refuses is still opened,
// so its analysis reports the refusal.
func (w *Workspace) documentOpened(uri string, version int, text string) {
	if _, err := lsputil.URIToPath(uri); err != nil {
		w.logger.Warn(
			"failed to parse document URI",
			slog.String("uri", uri),
			slog.Any("error", err),
		)
		return
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.docs.OpenDocument(uri, version, text)
}

func (w *Workspace) documentChanged(uri string, version int, text string) {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.docs.ChangeDocument(uri, version, text, w.logger)
}

// documentClosed closes a document and schedules every open entry whose last analysis may have read its text
// or published under its URI. The file's text is now the next open document's of that file, or the disk's.
func (w *Workspace) documentClosed(uri string) {
	w.mu.Lock()
	w.docs.RemoveDocument(uri)
	delete(w.snapshots, uri)

	publishedFromEntry := w.mapper.clearEntryPublications(uri)

	urisToClear := make([]string, 0)
	for pubURI := range publishedFromEntry {
		if !w.mapper.uriStillPublishedByOthers(pubURI) {
			urisToClear = append(urisToClear, pubURI)
		}
	}
	var readers []string
	for entryURI, snapshot := range w.snapshots {
		if snapshot.MayReadDocument(uri) || w.mapper.publishes(entryURI, uri) {
			readers = append(readers, entryURI)
		}
	}

	w.deps.updateDependencies(uri, nil, w.logger)
	w.mu.Unlock()

	for _, pubURI := range urisToClear {
		w.publishDiagnostics(pubURI, nil, nil)
		w.clearDiagHash(pubURI)
	}

	w.cancelPendingAnalysis(uri)
	for _, entryURI := range readers {
		w.scheduleAnalysis(entryURI)
	}
}

func (w *Workspace) reanalyzeOpenDocuments() {
	w.mu.RLock()
	uris := w.docs.AllOpenURIs()
	w.mu.RUnlock()

	for _, uri := range uris {
		w.scheduleAnalysis(uri)
	}
}

func (w *Workspace) scheduleAnalysis(uri string) {
	w.sched.schedule(uri, w.analyzeAndPublish)
}

func (w *Workspace) analyzeAndPublish(analyzeCtx context.Context, uri string) {
	if run, ok := w.analyzeDocument(analyzeCtx, uri); ok {
		w.publishDocumentAnalysis(uri, run)
	}
}

// documentAnalysis is one analysis of a document at the version it read.
type documentAnalysis struct {
	entryVersion int
	snapshot     *analysis.Snapshot
	err          error
}

// analyzeDocument analyzes the document's current text. It reports false when the document is not open, its
// URI is invalid or analyzeCtx was cancelled.
func (w *Workspace) analyzeDocument(analyzeCtx context.Context, uri string) (documentAnalysis, bool) {
	w.mu.RLock()
	doc, ok := w.docs.Open[uri]
	if !ok {
		w.mu.RUnlock()
		return documentAnalysis{}, false
	}
	entryVersion := doc.Version
	opened := w.docs.InOpenOrder()
	w.mu.RUnlock()

	// Resolved outside the lock, since this reads the disk.
	open, entry, resolveErr, ok := w.resolveOpen(opened, uri)
	if !ok {
		return documentAnalysis{}, false
	}

	// The analyzer never discovers a root. A path that does not resolve and a failed discovery are document
	// diagnostics, as the command line reports them.
	var snapshot *analysis.Snapshot
	var err error
	var moduleRoot, origin string
	rootErr := resolveErr
	if rootErr == nil {
		moduleRoot, origin, rootErr = w.FindModuleRoot(entry.Key)
	}
	if rootErr != nil {
		result := diag.NewCollector(diag.NoLimit)
		result.Collect(moduleroot.Issue(rootErr))
		snapshot, err = w.sched.analyzer.SnapshotForResult(entry, open, result.Result())
	} else {
		snapshot, err = w.sched.analyzer.Analyze(analyzeCtx, entry, open,
			analysis.Load{ModuleRoot: moduleRoot, Origin: origin})
	}

	if analyzeCtx.Err() != nil {
		w.logger.Debug(
			"analysis cancelled",
			slog.String("uri", uri),
			slog.Any("error", analyzeCtx.Err()),
		)
		return documentAnalysis{}, false
	}
	return documentAnalysis{entryVersion: entryVersion, snapshot: snapshot, err: err}, true
}

// resolveOpen resolves each open document's URI and returns them in open order, with the document at entryURI
// and its own refusal. A refused document has the zero identity, and false means entryURI is no open document
// or no file URI.
func (w *Workspace) resolveOpen(opened []docstate.Opened, entryURI string) (open []analysis.Document, entry analysis.Document, entryErr error, ok bool) {
	open = make([]analysis.Document, 0, len(opened))
	for _, o := range opened {
		doc := analysis.Document{URI: o.URI, Text: []byte(o.Text)}
		path, err := lsputil.URIToPath(o.URI)
		if err == nil {
			doc.ID, doc.Key, err = location.ResolveSourcePath(path)
		}
		if o.URI == entryURI {
			if path == "" {
				w.logger.Warn(
					"failed to parse document URI for analysis",
					slog.String("uri", entryURI),
					slog.Any("error", fmt.Errorf("%w: %w", lsperr.ErrInvalidURI, err)),
				)
				return nil, analysis.Document{}, nil, false
			}
			entry, entryErr, ok = doc, err, true
		}
		open = append(open, doc)
	}
	return open, entry, entryErr, ok
}

// publishDocumentAnalysis stores and publishes run unless the document moved past the version run read.
func (w *Workspace) publishDocumentAnalysis(uri string, run documentAnalysis) {
	snapshot, entryVersion := run.snapshot, run.entryVersion

	w.mu.RLock()
	currentDoc := w.docs.Open[uri]
	isStale := currentDoc == nil || currentDoc.Version != entryVersion
	w.mu.RUnlock()

	if isStale {
		w.logger.Debug(
			"skipping stale analysis results",
			slog.String("uri", uri),
			slog.Int("entry_version", entryVersion),
		)
		return
	}

	if run.err != nil {
		w.logger.Error(
			"analysis failed",
			slog.String("uri", uri),
			slog.Any("error", run.err),
		)
		if snapshot != nil {
			snapshot.EntryVersion = entryVersion
			w.mu.Lock()
			w.snapshots[uri] = snapshot
			w.mu.Unlock()
			w.recordDeps(uri, snapshot)
			w.publishSnapshotDiagnostics(uri, snapshot)
		}
		return
	}

	snapshot.EntryVersion = entryVersion

	w.mu.Lock()
	w.snapshots[uri] = snapshot
	w.mu.Unlock()

	w.recordDeps(uri, snapshot)

	w.publishSnapshotDiagnostics(uri, snapshot)
}

// FileChanged schedules the analyses a change of the file at uri may affect: every open document for a
// module-root marker, and otherwise the file's importers. A .yammm file's change also schedules each entry
// whose last analysis produced no schema.
func (w *Workspace) FileChanged(uri string, changeType protocol.UInteger) {
	// A marker moves the root of every document beneath it, and no document imports one.
	if path, err := lsputil.URIToPath(uri); err == nil && filepath.Base(path) == moduleroot.Marker {
		w.reanalyzeOpenDocuments()
		return
	}

	path, err := lsputil.URIToPath(uri)
	if err != nil {
		return
	}

	entries := make(map[string]struct{})
	w.mu.RLock()
	if id, err := location.SourceIDFromPath(path); err == nil {
		maps.Copy(entries, w.deps.reverseDependents(id))
	}
	if lsputil.IsYammmURI(uri) {
		for _, entryURI := range w.docs.AllOpenURIs() {
			if snapshot := w.snapshots[entryURI]; lsputil.IsYammmURI(entryURI) && (snapshot == nil || snapshot.Schema.IsZero()) {
				entries[entryURI] = struct{}{}
			}
		}
	}
	w.mu.RUnlock()

	for entryURI := range entries {
		w.scheduleAnalysis(entryURI)
	}
}

// recordDeps records the imports of snapshot's schema as uri's dependencies. An analysis that produced no
// schema knows no imports, so it keeps those of the last one that did.
func (w *Workspace) recordDeps(uri string, snapshot *analysis.Snapshot) {
	if snapshot.Schema.IsZero() {
		return
	}
	w.updateDeps(uri, snapshot.Imports)
}

func (w *Workspace) updateDeps(entryURI string, imports []location.SourceID) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.deps.updateDependencies(entryURI, imports, w.logger)
}

func (w *Workspace) cancelPendingAnalysis(uri string) {
	w.sched.cancelPending(uri)
}

// Shutdown cancels every pending and running analysis, and waits at most three seconds for those that run. No
// scheduled analysis starts after it.
func (w *Workspace) Shutdown() {
	w.sched.shutdown()
}

// FindModuleRoot returns the module root for a file path and the root's origin, as the loader finds them. An
// error is moduleroot.Resolve's: a marker that cannot be honoured, or a path that cannot be searched. The
// caller must not hold w.mu, since the search reads the disk.
func (w *Workspace) FindModuleRoot(path string) (root, origin string, err error) {
	w.mu.RLock()
	configured := w.config.ModuleRoot
	w.mu.RUnlock()
	// moduleroot.Issue gives the editor the command line's message, from the loader's own error.
	return moduleroot.Resolve(configured, path) //nolint:wrapcheck // the error is the loader's, unwrapped
}

// LatestSnapshot returns the latest analysis of uri, or nil when there is none.
func (w *Workspace) LatestSnapshot(uri string) *analysis.Snapshot {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.snapshots[uri]
}

// GetDocumentSnapshot returns a copy of the .yammm document at uri, or nil if it is not open.
func (w *Workspace) GetDocumentSnapshot(uri string) *docstate.Snapshot {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.docs.GetSnapshot(uri)
}
