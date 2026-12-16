package workspace

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/simon-lentz/yammm/internal/lsp/protocol"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/location"

	"github.com/simon-lentz/yammm/internal/lsp/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/docstate"
	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
)

type Config struct {
	// ModuleRoot is the module root imports resolve against. When it is empty, the root is the directory of
	// the nearest ancestor holding a yammm.mod marker, then the file's own directory.
	ModuleRoot string

	// DebounceDelay is the delay between a document change and its analysis. Zero or negative means
	// [DefaultDebounceDelay].
	DebounceDelay time.Duration
}

// Workspace holds the open documents and their analyses. It is safe for concurrent use.
type Workspace struct {
	// mu guards every field below it. publisher.mu is taken before it.
	mu sync.Mutex

	logger *slog.Logger
	config Config

	docs docstate.Overlay

	markdownDocs map[string]*markdownDocument

	// snapshots holds the analysis last accepted for each entry URI.
	snapshots map[string]*analysis.Snapshot

	// membership counts the opens and closes of .yammm documents, and disk the file changes. changes holds the
	// latest file changes, the first of them numbered changesFrom.
	membership, disk uint64
	changes          []fileChange
	changesFrom      uint64

	// settled is closed and replaced each time an analysis ends, accepted or not.
	settled chan struct{}

	sched *analysisScheduler

	pub publisher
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
		logger:       logger.With(slog.String("component", "workspace")),
		config:       cfg,
		snapshots:    make(map[string]*analysis.Snapshot),
		markdownDocs: make(map[string]*markdownDocument),
		settled:      make(chan struct{}),
		sched:        newAnalysisScheduler(logger, bgCtx, bgCancel, cfg.DebounceDelay),
		pub:          newPublisher(),
	}
}

// SetNotifier sets the function that sends diagnostics to the client. nil drops them.
func (w *Workspace) SetNotifier(fn NotifyFunc) {
	w.pub.mu.Lock()
	w.pub.notify = fn
	w.pub.mu.Unlock()
}

// OpenDocument opens a yammm document and analyses it before it returns. A Markdown document open under uri
// is closed first.
func (w *Workspace) OpenDocument(uri string, version int, text string) {
	if w.isMarkdown(uri) {
		w.markdownDocumentClosed(uri)
	}
	if !w.documentOpened(uri, version, text) {
		return
	}
	w.analyzeAndPublish(w.sched.backgroundContext(), uri)
	w.scheduleReaders(uri, w.readersOfOpened(uri))
}

// OpenMarkdownDocument opens a Markdown document and analyses its yammm code blocks before it returns. A yammm
// document open under uri is closed first.
func (w *Workspace) OpenMarkdownDocument(uri string, version int, text string) {
	if w.isOpen(uri) {
		w.CloseDocument(uri)
	}
	w.markdownDocumentOpened(uri, version, text)
	w.AnalyzeMarkdownAndPublish(w.sched.backgroundContext(), uri)
}

// ChangeDocument replaces an open document's text and schedules its analysis and that of every entry that
// read it. text is the whole document.
func (w *Workspace) ChangeDocument(uri string, version int, text string) {
	switch {
	case w.isMarkdown(uri):
		w.markdownDocumentChanged(uri, version, text)
		w.scheduleMarkdownAnalysis(uri)
	case w.isOpen(uri):
		w.mu.Lock()
		w.docs.ChangeDocument(uri, version, text, w.logger)
		readers := w.readersLocked(func(s *analysis.Snapshot) bool { return s.ReadsDocument(uri) })
		w.mu.Unlock()
		w.scheduleAnalysis(uri)
		w.scheduleReaders(uri, readers)
	default:
		w.logger.Debug("ignoring change of a document not open", slog.String("uri", uri))
	}
}

// CloseDocument forgets a document and what its analysis published, and schedules every entry that read its
// text, which is now the next open document's of that file, or the disk's.
func (w *Workspace) CloseDocument(uri string) {
	switch {
	case w.isMarkdown(uri):
		w.markdownDocumentClosed(uri)
	case w.isOpen(uri):
		w.pub.mu.Lock()
		w.mu.Lock()
		w.docs.RemoveDocument(uri)
		delete(w.snapshots, uri)
		w.membership++
		readers := w.readersLocked(func(s *analysis.Snapshot) bool { return s.ReadsDocument(uri) })
		w.settleLocked()
		versions := w.versionsLocked()
		w.mu.Unlock()
		w.pub.closed(uri, versions)
		w.pub.mu.Unlock()

		w.sched.cancelPending(uri)
		w.scheduleReaders(uri, readers)
	default:
		w.logger.Debug("ignoring close of a document not open", slog.String("uri", uri))
	}
}

// documentOpened opens a document under the URI the client sent, and reports false for one that is no file
// URI. A path the resolver refuses is still opened, so its analysis reports the refusal.
func (w *Workspace) documentOpened(uri string, version int, text string) bool {
	if _, err := lsputil.URIToPath(uri); err != nil {
		w.logger.Warn(
			"failed to parse document URI",
			slog.String("uri", uri),
			slog.Any("error", err),
		)
		return false
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.docs.OpenDocument(uri, version, text)
	w.membership++
	return true
}

// readersOfOpened returns the entries whose analysis read the file uri now names, or found no schema, which a
// missing import may explain.
func (w *Workspace) readersOfOpened(uri string) []string {
	var id location.SourceID
	if path, err := lsputil.URIToPath(uri); err == nil {
		id, _ = location.SourceIDFromPath(path) //nolint:errcheck // a refused path names no source another entry read
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.readersLocked(func(s *analysis.Snapshot) bool {
		return (!id.IsZero() && s.Reads(id)) || s.Schema.IsZero()
	})
}

// readersLocked returns every open .yammm entry whose accepted analysis reads says it read.
func (w *Workspace) readersLocked(reads func(*analysis.Snapshot) bool) []string {
	var entries []string
	for entryURI, snapshot := range w.snapshots {
		if reads(snapshot) {
			entries = append(entries, entryURI)
		}
	}
	return entries
}

func (w *Workspace) scheduleReaders(uri string, readers []string) {
	for _, entryURI := range readers {
		if entryURI != uri {
			w.scheduleAnalysis(entryURI)
		}
	}
}

func (w *Workspace) reanalyzeOpenDocuments() {
	w.mu.Lock()
	uris := w.docs.AllOpenURIs()
	w.mu.Unlock()

	for _, uri := range uris {
		w.scheduleAnalysis(uri)
	}
}

func (w *Workspace) scheduleAnalysis(uri string) {
	w.sched.schedule(uri, w.analyzeAndPublish)
}

// analyzeAndPublish analyzes the document at uri and publishes the analysis, again until one is current or
// analyzeCtx ends.
func (w *Workspace) analyzeAndPublish(analyzeCtx context.Context, uri string) {
	for analyzeCtx.Err() == nil {
		run, ok := w.analyzeDocument(analyzeCtx, uri)
		if !ok || !w.publishDocumentAnalysis(uri, run) {
			return
		}
	}
}

// documentAnalysis is one analysis of a document and the state it read: the document versions, the opens and
// closes, and the file changes.
type documentAnalysis struct {
	entryVersion     int
	versions         map[string]int
	membership, disk uint64
	snapshot         *analysis.Snapshot
	err              error
}

// analyzeDocument analyzes the document's current text. It reports false when the document is not open, its
// URI is invalid or analyzeCtx was cancelled.
func (w *Workspace) analyzeDocument(analyzeCtx context.Context, uri string) (documentAnalysis, bool) {
	w.mu.Lock()
	doc, ok := w.docs.Open[uri]
	if !ok {
		w.mu.Unlock()
		return documentAnalysis{}, false
	}
	run := documentAnalysis{
		entryVersion: doc.Version,
		versions:     w.docs.Versions(),
		membership:   w.membership,
		disk:         w.disk,
	}
	opened := w.docs.InOpenOrder()
	w.mu.Unlock()

	// Resolved outside the lock, since this reads the disk.
	open, entry, resolveErr, ok := w.resolveOpen(opened, uri)
	if !ok {
		return documentAnalysis{}, false
	}

	// The analyzer never discovers a root. A path that does not resolve and a failed discovery are document
	// diagnostics, as the command line reports them.
	var moduleRoot, origin string
	rootErr := resolveErr
	if rootErr == nil {
		moduleRoot, origin, rootErr = w.FindModuleRoot(entry.Key)
	}
	if rootErr != nil {
		result := diag.NewCollector(diag.NoLimit)
		result.Collect(moduleroot.Issue(rootErr))
		run.snapshot, run.err = w.sched.analyzer.SnapshotForResult(entry, open, result.Result())
	} else {
		run.snapshot, run.err = w.sched.analyzer.Analyze(analyzeCtx, entry, open,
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
	return run, true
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
					slog.Any("error", fmt.Errorf("invalid document URI: %w", err)),
				)
				return nil, analysis.Document{}, nil, false
			}
			entry, entryErr, ok = doc, err, true
		}
		open = append(open, doc)
	}
	return open, entry, entryErr, ok
}

// publishDocumentAnalysis accepts run and publishes it when it is current. It reports whether the document is
// to be analysed again: run is outdated and the document still open.
func (w *Workspace) publishDocumentAnalysis(uri string, run documentAnalysis) bool {
	if run.err != nil {
		w.logger.Error("analysis failed", slog.String("uri", uri), slog.Any("error", run.err))
	}

	w.pub.mu.Lock()
	defer w.pub.mu.Unlock()

	w.mu.Lock()
	current := w.currentLocked(uri, run)
	if current {
		run.snapshot.EntryVersion = run.entryVersion
		w.snapshots[uri] = run.snapshot
	}
	_, open := w.docs.Open[uri]
	versions := w.versionsLocked()
	w.settleLocked()
	w.mu.Unlock()

	if !current {
		w.logger.Debug("analysis outdated by a later change", slog.String("uri", uri), slog.Int("entry_version", run.entryVersion))
		return open
	}
	w.pub.publish(uri, contributions(run.snapshot), versions)
	return false
}

// currentLocked reports whether nothing run read has changed: the entry and every open document it read are at
// the versions it read, no document opened or closed, and no file changed under an analysis that read a file
// or found no schema, which a missing file may explain.
func (w *Workspace) currentLocked(uri string, run documentAnalysis) bool {
	doc, open := w.docs.Open[uri]
	if !open || doc.Version != run.entryVersion || run.membership != w.membership {
		return false
	}
	s := run.snapshot
	if w.changedSinceLocked(run.disk, s) {
		return false
	}
	for docURI, d := range w.docs.Open {
		if d.Version != run.versions[docURI] && s.ReadsDocument(docURI) {
			return false
		}
	}
	return true
}

// maxFileChanges bounds the file changes the workspace keeps. An analysis that started before the oldest kept
// is outdated by any file change.
const maxFileChanges = 1024

// fileChange is one watched-file change, and whether it names a module-root marker.
type fileChange struct {
	analysis.FileChange
	marker bool
}

// reaches reports whether c can change what s read: a marker moves every root, and a file can explain a
// schema s did not find.
func (c fileChange) reaches(s *analysis.Snapshot) bool {
	return c.marker || s.ReadsFile(c.FileChange) || s.Schema.IsZero()
}

func (w *Workspace) recordChangeLocked(c fileChange) {
	w.disk++
	w.changes = append(w.changes, c)
	if len(w.changes) > 2*maxFileChanges {
		w.changes = slices.Clone(w.changes[len(w.changes)-maxFileChanges:])
		w.changesFrom = w.disk - maxFileChanges
	}
}

// changedSinceLocked reports whether a file change after the first disk changes can change what s read.
func (w *Workspace) changedSinceLocked(disk uint64, s *analysis.Snapshot) bool {
	if disk < w.changesFrom {
		return true
	}
	return slices.ContainsFunc(w.changes[disk-w.changesFrom:], func(c fileChange) bool { return c.reaches(s) })
}

// settleLocked wakes every request that waits for an analysis.
func (w *Workspace) settleLocked() {
	close(w.settled)
	w.settled = make(chan struct{})
}

// versionsLocked returns the version of every open document.
func (w *Workspace) versionsLocked() map[string]int {
	versions := w.docs.Versions()
	for uri, md := range w.markdownDocs {
		versions[uri] = md.Version
	}
	return versions
}

// FileChanged schedules the analyses a change of the file or directory at uri may affect: every open document
// for a module-root marker, and otherwise every entry that read it, read through it, or found no schema, which
// a missing file may explain.
func (w *Workspace) FileChanged(uri string, _ protocol.UInteger) {
	path, err := lsputil.URIToPath(uri)
	if err != nil {
		return
	}
	change := fileChange{FileChange: analysis.NewFileChange(path), marker: filepath.Base(path) == moduleroot.Marker}
	w.mu.Lock()
	w.recordChangeLocked(change)
	readers := w.readersLocked(change.reaches)
	w.mu.Unlock()

	// A marker moves the root of every document beneath it, and no document imports one.
	if change.marker {
		w.reanalyzeOpenDocuments()
		return
	}
	w.scheduleReaders("", readers)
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
	// moduleroot.Issue gives the editor the command line's message, from the loader's own error.
	return moduleroot.Resolve(w.config.ModuleRoot, path) //nolint:wrapcheck // the error is the loader's, unwrapped
}

// Current returns the analysis of the open .yammm document at uri and the text it read, once the analysis of
// the version open when it was called is accepted. It returns nil when the document is not open or ctx ends.
func (w *Workspace) Current(ctx context.Context, uri string) (*analysis.Snapshot, *docstate.Snapshot) {
	target, seen := 0, false
	for {
		w.mu.Lock()
		doc := w.docs.Open[uri]
		if doc == nil {
			w.mu.Unlock()
			return nil, nil
		}
		if !seen {
			target, seen = doc.Version, true
		}
		if s := w.snapshots[uri]; s != nil && (s.EntryVersion == doc.Version || s.EntryVersion == target) {
			text := doc.Text
			if s.EntryVersion != doc.Version {
				content, _ := s.Sources.ContentBySource(s.EntrySourceID)
				text = string(content)
			}
			w.mu.Unlock()
			return s, &docstate.Snapshot{URI: uri, Version: s.EntryVersion, Text: text}
		}
		settled := w.settled
		w.mu.Unlock()

		w.sched.flush(uri)
		select {
		case <-settled:
		case <-ctx.Done():
			return nil, nil
		case <-w.sched.backgroundContext().Done():
			return nil, nil
		}
	}
}

// GetDocumentSnapshot returns a copy of the .yammm document at uri, or nil if it is not open.
func (w *Workspace) GetDocumentSnapshot(uri string) *docstate.Snapshot {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.docs.GetSnapshot(uri)
}

// waitForMarkdown is [Workspace.Current] for a markdown document: its blocks and their analyses, once those
// of its current text are accepted.
func (w *Workspace) waitForMarkdown(ctx context.Context, uri string) *MarkdownDocumentSnapshot {
	for {
		w.mu.Lock()
		md := w.markdownDocs[uri]
		if md == nil {
			w.mu.Unlock()
			return nil
		}
		if md.analyzed && md.AnalyzedVersion == md.Version {
			snap := md.snapshot()
			w.mu.Unlock()
			return snap
		}
		settled := w.settled
		w.mu.Unlock()

		w.sched.flush(uri)
		select {
		case <-settled:
		case <-ctx.Done():
			return nil
		case <-w.sched.backgroundContext().Done():
			return nil
		}
	}
}

// isMarkdown reports whether uri is an open markdown document.
func (w *Workspace) isMarkdown(uri string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, ok := w.markdownDocs[uri]
	return ok
}

func (w *Workspace) isOpen(uri string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, ok := w.docs.Open[uri]
	return ok
}
