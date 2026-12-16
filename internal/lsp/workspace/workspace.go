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

	// accepted holds the analysis last accepted for each entry URI.
	accepted map[string]documentAnalysis

	// seq counts the changes of what an analysis can read. changes holds the latest of them, the first numbered
	// changesFrom.
	seq         uint64
	changes     []change
	changesFrom uint64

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
		accepted:     make(map[string]documentAnalysis),
		markdownDocs: make(map[string]*markdownDocument),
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
	readers, ok := w.documentOpened(uri, version, text)
	if !ok {
		return
	}
	w.analyzeAndPublish(w.sched.backgroundContext(), uri)
	w.scheduleReaders(uri, readers)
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
		readers := w.recordLocked(change{kind: changedText, uri: uri})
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
		delete(w.accepted, uri)
		readers := w.recordLocked(change{kind: changedText, uri: uri})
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

// documentOpened opens a document under the URI the client sent, and returns the entries whose accepted
// analysis the open reaches. It reports false for a URI that is no file URI; a path the resolver refuses is
// still opened, so its analysis reports the refusal.
func (w *Workspace) documentOpened(uri string, version int, text string) ([]string, bool) {
	path, err := lsputil.URIToPath(uri)
	if err != nil {
		w.logger.Warn(
			"failed to parse document URI",
			slog.String("uri", uri),
			slog.Any("error", err),
		)
		return nil, false
	}
	// Resolved outside the lock, since this reads the disk.
	id, _ := location.SourceIDFromPath(path) //nolint:errcheck // a refused path names no source an entry read

	w.mu.Lock()
	defer w.mu.Unlock()
	w.docs.OpenDocument(uri, version, text)
	return w.recordLocked(change{kind: openedDocument, uri: uri, id: id}), true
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

// documentAnalysis is one analysis of a document: the entry's version and text it read, and seq, the number of
// changes recorded when it started.
type documentAnalysis struct {
	entryVersion int
	entryText    string
	seq          uint64
	snapshot     *analysis.Snapshot
	err          error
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
	run := documentAnalysis{entryVersion: doc.Version, entryText: doc.Text, seq: w.seq}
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
		w.accepted[uri] = run
	}
	_, open := w.docs.Open[uri]
	versions := w.versionsLocked()
	w.mu.Unlock()

	if !current {
		w.logger.Debug("analysis outdated by a later change", slog.String("uri", uri), slog.Int("entry_version", run.entryVersion))
		return open
	}
	w.pub.publish(uri, contributions(run.snapshot), versions)
	return false
}

// currentLocked reports whether the entry is open and no change since run started reaches it.
func (w *Workspace) currentLocked(uri string, run documentAnalysis) bool {
	_, open := w.docs.Open[uri]
	return open && !w.changedLocked(uri, run, w.seq)
}

// changedLocked reports whether a change numbered from run's start up to until reaches it. Every change before
// the oldest kept reaches an analysis that started before it.
func (w *Workspace) changedLocked(entry string, run documentAnalysis, until uint64) bool {
	if run.seq < w.changesFrom {
		return true
	}
	return slices.ContainsFunc(w.changes[run.seq-w.changesFrom:until-w.changesFrom], func(c change) bool {
		return c.reaches(entry, run.snapshot)
	})
}

// maxChanges bounds the changes the workspace keeps.
const maxChanges = 1024

type changeKind int

const (
	changedText    changeKind = iota // a document's text changed, or the document closed
	openedDocument                   // a document opened, or opened again in place of its text
	changedFile                      // a watched file or directory changed
)

// change is one change of what an analysis can read.
type change struct {
	kind   changeKind
	uri    string            // the document
	id     location.SourceID // the opened document's identity, zero when the resolver refused it
	file   analysis.FileChange
	marker bool // the file is a module-root marker
}

// reaches reports whether c can change what the analysis of entry that produced s read. An opened document or
// a file can explain a schema s did not find, and a marker moves every root.
func (c change) reaches(entry string, s *analysis.Snapshot) bool {
	switch c.kind {
	case changedText:
		return c.uri == entry || s.ReadsDocument(c.uri)
	case openedDocument:
		return (!c.id.IsZero() && s.Reads(c.id)) || s.Schema.IsZero()
	default:
		return c.marker || s.ReadsFile(c.file) || s.Schema.IsZero()
	}
}

// recordLocked records c and returns the entries whose accepted analysis it reaches.
func (w *Workspace) recordLocked(c change) []string {
	w.changes = append(w.changes, c)
	w.seq++
	var readers []string
	for entry, run := range w.accepted {
		if c.reaches(entry, run.snapshot) {
			readers = append(readers, entry)
		}
	}
	if len(w.changes) > 2*maxChanges {
		w.trimLocked()
	}
	return readers
}

// trimLocked keeps the latest maxChanges changes, and moves each accepted analysis that no dropped change
// reaches past them, since no change scheduled its entry.
func (w *Workspace) trimLocked() {
	from := w.seq - maxChanges
	for entry, run := range w.accepted {
		if run.seq < from && !w.changedLocked(entry, run, from) {
			run.seq = from
			w.accepted[entry] = run
		}
	}
	w.changes = slices.Clone(w.changes[len(w.changes)-maxChanges:])
	w.changesFrom = from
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
	c := change{kind: changedFile, file: analysis.NewFileChange(path), marker: filepath.Base(path) == moduleroot.Marker}
	w.mu.Lock()
	readers := w.recordLocked(c)
	w.mu.Unlock()

	// A marker moves the root of every document beneath it, and no document imports one.
	if c.marker {
		w.reanalyzeOpenDocuments()
		return
	}
	w.scheduleReaders("", readers)
}

// Shutdown cancels every analysis and waits at most three seconds for the scheduled and the requested analyses
// that run. Neither kind starts after it.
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

// Current returns the analysis of the open .yammm document at uri and the document's text it read: the
// accepted analysis when nothing it read has changed, else an analysis of the current text that concurrent
// requests share, accepted when nothing changed while it ran. It returns nil when the document is not open, ctx
// ends first or the workspace has shut down.
func (w *Workspace) Current(ctx context.Context, uri string) (*analysis.Snapshot, *docstate.Snapshot) {
	w.mu.Lock()
	run, ok := w.accepted[uri]
	ok = ok && w.currentLocked(uri, run)
	key := requestKey{uri: uri, seq: w.seq}
	w.mu.Unlock()
	if !ok {
		run, ok = request(ctx, w.sched, key, func(ctx context.Context) (documentAnalysis, bool) {
			run, ok := w.analyzeDocument(ctx, uri)
			if ok {
				w.publishDocumentAnalysis(uri, run)
			}
			return run, ok
		})
		if !ok {
			return nil, nil
		}
	}
	return run.snapshot, &docstate.Snapshot{URI: uri, Version: run.entryVersion, Text: run.entryText}
}

// GetDocumentSnapshot returns a copy of the .yammm document at uri, or nil if it is not open.
func (w *Workspace) GetDocumentSnapshot(uri string) *docstate.Snapshot {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.docs.GetSnapshot(uri)
}

// currentMarkdown is [Workspace.Current] for a markdown document: its blocks and their analyses.
func (w *Workspace) currentMarkdown(ctx context.Context, uri string) *MarkdownDocumentSnapshot {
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
	key := requestKey{uri: uri, markdown: true, version: md.Version}
	w.mu.Unlock()
	run, ok := request(ctx, w.sched, key, func(ctx context.Context) (markdownAnalysis, bool) {
		run, ok := w.analyzeMarkdown(ctx, uri)
		if ok {
			w.publishMarkdownAnalysis(uri, run)
		}
		return run, ok
	})
	if !ok {
		return nil
	}
	return run.snapshot(uri)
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
