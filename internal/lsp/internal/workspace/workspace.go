package workspace

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/simon-lentz/yammm/internal/lsp/internal/protocol"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/hostpath"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/location"

	"github.com/simon-lentz/yammm/internal/lsp/internal/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/internal/docstate"
	"github.com/simon-lentz/yammm/internal/lsp/internal/lsperr"
	"github.com/simon-lentz/yammm/internal/lsp/internal/lsputil"
)

// Config holds workspace configuration.
type Config struct {
	// ModuleRoot overrides the computed module root for import resolution.
	// What it overrides, in order: the directory of the nearest ancestor
	// holding a yammm.mod marker, then the workspace folder containing the
	// file, then the file's own directory.
	ModuleRoot string

	// DebounceDelay is the delay between a document change and the analysis
	// it triggers. Zero or negative means DefaultDebounceDelay. Tests use a
	// small value (e.g., 1ms) to make temporal behavior deterministic.
	DebounceDelay time.Duration
}

// NotifyFunc is a function that sends LSP notifications.
// This type decouples notification sending from transport details.
type NotifyFunc func(method string, params any)

// Workspace manages the state of open documents and analysis results.
//
// Lock ordering: debounceMu must never be acquired while holding mu.
// Methods that need both must release mu before acquiring debounceMu.
type Workspace struct {
	// mu protects: docs, snapshots, deps, mapper, roots.
	mu sync.RWMutex

	logger *slog.Logger
	config Config

	// notifyFn sends LSP notifications. Set once via SetNotifier after the
	// transport is available (RunStdio or test harness setup). Nil-safe:
	// workspace operations tolerate a nil notifier (diagnostics are silently
	// dropped). Protected by notifyMu for safe concurrent read access.
	notifyMu sync.RWMutex
	notifyFn NotifyFunc

	// Workspace roots (from workspaceFolders)
	roots []string

	// docs stores open .yammm document state (overlays, snapshots, line state).
	docs docstate.Overlay

	// markdownDocs stores open markdown document state keyed by URI.
	markdownDocs map[string]*markdownDocument

	// Latest analysis snapshots keyed by entry URI
	snapshots map[string]*analysis.Snapshot

	// deps tracks forward and reverse import dependencies between entry files.
	deps depGraph

	// sched manages debounced analysis scheduling and background context.
	// Has its own debounceMu lock (must never be acquired while holding mu).
	sched *analysisScheduler

	// mapper tracks the URIs each entry's analysis published under.
	mapper uriMapper

	// diagHash holds hash-based diagnostic deduplication state.
	// Separate from mu because publishDiagnostics is called outside the
	// workspace lock (to avoid deadlock on I/O).
	diagHash diagHashState
}

// NewWorkspace creates a new workspace.
// If logger is nil, slog.Default() is used.
func NewWorkspace(logger *slog.Logger, cfg Config) *Workspace {
	if logger == nil {
		logger = slog.Default()
	}

	// The server's Config.ApplyDefaults makes ModuleRoot absolute and resolves
	// nothing; each analysis judges it. Clean it for direct construction in tests.
	if cfg.ModuleRoot != "" {
		cfg.ModuleRoot = filepath.Clean(cfg.ModuleRoot)
	}

	bgCtx, bgCancel := context.WithCancel(context.Background())

	return &Workspace{
		logger:    logger.With(slog.String("component", "workspace")),
		config:    cfg,
		roots:     make([]string, 0),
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

// SetNotifier sets the notification function used to push diagnostics
// to the client. Called once after the transport is available. Nil-safe:
// passing nil disables notifications (useful in tests).
func (w *Workspace) SetNotifier(fn NotifyFunc) {
	w.notifyMu.Lock()
	w.notifyFn = fn
	w.notifyMu.Unlock()
}

// OpenDocument stores document state and triggers immediate analysis.
// Routes to yammm or markdown handling based on URI extension.
// Unsupported file types are silently ignored (debug logged).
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

// ChangeDocument updates document text and schedules debounced analysis.
// The text parameter is the full document content (full-sync mode).
// Protocol-level content change extraction is handled at the server boundary.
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

// CloseDocument cleans up document state and clears diagnostics.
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

// AddRoot adds a workspace root.
func (w *Workspace) AddRoot(uri string) {
	w.mu.Lock()
	defer w.mu.Unlock()

	path, err := lsputil.URIToPath(uri)
	if err != nil {
		w.logger.Warn(
			"failed to parse workspace root URI",
			slog.String("uri", uri),
			slog.Any("error", err),
		)
		return
	}

	canonicalPath, err := hostpath.Resolve(path)
	if err != nil {
		w.logger.Warn("failed to resolve workspace root", slog.String("uri", uri), slog.Any("error", err))
		return
	}

	if slices.Contains(w.roots, canonicalPath) {
		w.logger.Debug("workspace root already exists", slog.String("path", canonicalPath))
		return
	}

	w.roots = append(w.roots, canonicalPath)
	w.logger.Debug("added workspace root", slog.String("path", canonicalPath))
}

// RemoveRoot removes a workspace root.
func (w *Workspace) RemoveRoot(uri string) {
	w.mu.Lock()
	defer w.mu.Unlock()

	path, err := lsputil.URIToPath(uri)
	if err != nil {
		w.logger.Warn(
			"failed to parse workspace root URI for removal",
			slog.String("uri", uri),
			slog.Any("error", err),
		)
		return
	}

	canonicalPath, err := hostpath.Resolve(path)
	if err != nil {
		w.logger.Warn("failed to resolve workspace root for removal", slog.String("uri", uri), slog.Any("error", err))
		return
	}

	lenBefore := len(w.roots)
	w.roots = slices.DeleteFunc(w.roots, func(root string) bool {
		return root == canonicalPath
	})
	removed := len(w.roots) < lenBefore

	if removed {
		w.logger.Debug("removed workspace root", slog.String("path", canonicalPath))
	} else {
		w.logger.Debug("workspace root not found for removal", slog.String("path", canonicalPath))
	}
}

// documentOpened opens a document under the URI the client sent. Each analysis
// resolves it: a path the resolver refuses is still opened, so its analysis
// reports the refusal.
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

// documentChanged handles a document content change.
func (w *Workspace) documentChanged(uri string, version int, text string) {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.docs.ChangeDocument(uri, version, text, w.logger)
}

// documentClosed handles a document being closed. Every open entry whose last
// analysis may have read the document's text, or published under its URI, is
// analysed again: the document no longer names its file, and the next open
// document of that file, or the disk, is its text.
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

// ReanalyzeOpenDocuments triggers re-analysis of all open documents.
func (w *Workspace) ReanalyzeOpenDocuments() {
	w.mu.RLock()
	uris := w.docs.AllOpenURIs()
	w.mu.RUnlock()

	for _, uri := range uris {
		w.scheduleAnalysis(uri)
	}
}

// scheduleAnalysis schedules a debounced analysis for the given document.
func (w *Workspace) scheduleAnalysis(uri string) {
	w.sched.schedule(uri, w.analyzeAndPublish)
}

// analyzeAndPublish analyzes a document and publishes diagnostics.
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

// analyzeDocument analyzes the document's current text. It reports false when
// the document is not open, its URI is invalid or analyzeCtx was cancelled.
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

	// Every open document is resolved once, outside the lock, so a link
	// retargeted since the document opened is analysed as the file it names now.
	open, entry, resolveErr, ok := w.resolveOpen(opened, uri)
	if !ok {
		return documentAnalysis{}, false
	}

	// The root is found before the analyzer is called: the analyzer takes a
	// root as an argument and never discovers one. A path that cannot be
	// resolved, like a discovery failure, is a document diagnostic rather than a
	// dropped analysis — the editor says what the CLI says, because
	// moduleroot.Issue builds it for both.
	var snapshot *analysis.Snapshot
	var err error
	var moduleRoot string
	rootErr := resolveErr
	if rootErr == nil {
		moduleRoot, rootErr = w.FindModuleRoot(entry.Key)
	}
	if rootErr != nil {
		result := diag.NewCollector(diag.NoLimit)
		result.Collect(moduleroot.Issue(rootErr))
		snapshot, err = w.sched.analyzer.SnapshotForResult(entry, open, result.Result())
	} else {
		// A configured root is the operator's, judged as the command line
		// judges --module-root; every other root is the root discovery found.
		snapshot, err = w.sched.analyzer.Analyze(analyzeCtx, entry, open,
			analysis.Load{ModuleRoot: moduleRoot, OpenRootAtStart: w.config.ModuleRoot != ""})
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

// resolveOpen resolves each open document's URI by [location.ResolveSourcePath]
// and returns them in open order, with the document at entryURI and its own
// refusal. A document the resolver refuses has the zero identity. It reports
// false when entryURI is no open document or no file URI.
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

// publishDocumentAnalysis stores and publishes run unless the document moved
// past the version run read.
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

// FileChanged handles a watched file change notification.
func (w *Workspace) FileChanged(uri string, changeType protocol.UInteger) {
	// A marker event moves the root for every document beneath it, and no
	// document declares a dependency on it, so the reverse-dependency map
	// below would find nothing. Handled before the source-identity conversion
	// because a marker is not a source. Nothing is stored: this is a refresh,
	// not a cache.
	if path, err := lsputil.URIToPath(uri); err == nil && filepath.Base(path) == moduleroot.Marker {
		w.ReanalyzeOpenDocuments()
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

// recordDeps records the imports of snapshot's schema as uri's dependencies.
// An analysis that produced no schema knows no imports, so it keeps the
// dependencies of the last one that did. [Workspace.FileChanged] analyses such
// an entry again at any schema file's change, since it may depend on a file it
// could not read or that did not exist.
func (w *Workspace) recordDeps(uri string, snapshot *analysis.Snapshot) {
	if snapshot.Schema.IsZero() {
		return
	}
	w.updateDeps(uri, snapshot.Imports)
}

// updateDeps updates the dependency tracking for an entry file.
func (w *Workspace) updateDeps(entryURI string, imports []location.SourceID) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.deps.updateDependencies(entryURI, imports, w.logger)
}

// cancelPendingAnalysis cancels any pending analysis for a URI.
func (w *Workspace) cancelPendingAnalysis(uri string) {
	w.sched.cancelPending(uri)
}

// Shutdown cancels all pending analysis operations.
// Exported because Server.Close() calls this from the lsp package, and tests
// that construct Workspace directly (without Server) need cleanup access.
// Production code outside the workspace package should prefer Server.Close(),
// which calls Shutdown() as step 1 of its ordered shutdown sequence.
func (w *Workspace) Shutdown() {
	w.sched.shutdown()
}

// FindModuleRoot finds the module root for a file path, over four tiers: the
// configured root, then the directory of the nearest ancestor holding a
// module-root marker, then the nearest workspace folder containing the file,
// then the file's own directory.
//
// The marker beats the workspace folder because the marker is a file the
// author committed and the folder is wherever the editor happened to be
// opened. The folder tier survives for a workspace carrying no marker, and
// goes dead the moment one is added.
//
// An error means a marker exists and cannot be honoured. It is returned rather
// than swallowed: falling through to the folder would be the silently ignored
// marker that discovery exists to remove.
//
// This method acquires its own lock to safely read w.roots and w.config.
// Callers must NOT hold w.mu when calling this method to avoid deadlock.
func (w *Workspace) FindModuleRoot(path string) (string, error) {
	// The configured root and a copy of the folder list are read under the
	// lock; the marker walk is filesystem I/O and runs outside it, on every
	// debounced analysis.
	w.mu.RLock()
	configured := w.config.ModuleRoot
	roots := slices.Clone(w.roots)
	w.mu.RUnlock()

	if configured != "" {
		return configured, nil
	}

	// No cache: the editor cannot see a marker being created or deleted, and
	// a cached miss would be the ignored marker again. A marker event
	// re-analyzes instead (see FileChanged).
	switch root, found, err := moduleroot.Find(filepath.Dir(path)); {
	case err != nil:
		return "", fmt.Errorf("discover module root for %q: %w", path, err)
	case found:
		return root, nil
	}

	var nearest string
	for _, root := range roots {
		// A folder holds the file only when the file lies below it, so a folder
		// that names the document itself is no module root. A volume root such
		// as / or C:\ already ends in the separator.
		below := root
		if !strings.HasSuffix(below, string(filepath.Separator)) {
			below += string(filepath.Separator)
		}
		if strings.HasPrefix(path, below) && len(root) > len(nearest) {
			nearest = root
		}
	}
	if nearest != "" {
		return nearest, nil
	}

	return filepath.Dir(path), nil
}

// LatestSnapshot returns the latest snapshot for a URI.
func (w *Workspace) LatestSnapshot(uri string) *analysis.Snapshot {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.snapshots[uri]
}

// GetDocumentSnapshot returns an immutable snapshot of the document for a URI.
func (w *Workspace) GetDocumentSnapshot(uri string) *docstate.Snapshot {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.docs.GetSnapshot(uri)
}
