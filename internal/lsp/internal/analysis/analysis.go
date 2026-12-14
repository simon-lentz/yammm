// Package analysis wraps schema loading and validation for LSP analysis snapshots.
package analysis

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/simon-lentz/yammm/internal/loadopt"
	"github.com/simon-lentz/yammm/internal/lsp/internal/protocol"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"

	"github.com/simon-lentz/yammm/internal/lsp/internal/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/internal/symbols"
)

// diagnosticSource is the value used for the Source field in LSP diagnostics.
const diagnosticSource = "yammm"

// analysisIssueLimit is the most issues one analysis publishes, warnings and
// failures together. Past it the collector keeps the most severe.
const analysisIssueLimit = 100

// Document is one open document, or one markdown block, as the caller of an
// analysis resolved it. The loader resolves a file-backed Key again; a block's
// Key is a key under the synthetic root and reaches no filesystem.
type Document struct {
	// URI is the client's URI of the document the source is in.
	URI string

	// ID is the identity the loader derives from Key. The zero ID is a
	// document the resolver refused at this analysis: it is no source of any
	// load.
	ID location.SourceID

	// Key is what the loader is handed for the source: its host path, or a
	// block's key under the synthetic root.
	Key string

	// Text is the source's content.
	Text []byte
}

// Snapshot represents the analysis result for a single entry file. Once the
// workspace publishes it, nothing changes it. It holds what the LSP features
// read of an analysis: the parsed schema, diagnostics, symbol indices, source
// content for position conversion, the module root, the entry's version and
// its imported paths.
//
// Snapshots are created by [Analyzer.Analyze] and [Analyzer.SnapshotForResult].
// [github.com/simon-lentz/yammm/internal/lsp/internal/workspace.Workspace] keeps the
// latest one per entry file URI, and a markdown document's block snapshots in
// a list of its own. An edit schedules a new analysis, which replaces the
// previous snapshot when it completes; an analysis a later edit overtakes is
// cancelled and its result dropped.
type Snapshot struct {
	// CreatedAt records when this snapshot was created.
	CreatedAt time.Time

	// EntrySourceID identifies the entry that was analyzed, as this analysis
	// resolved it. It is the zero ID for a document the resolver refused.
	EntrySourceID location.SourceID

	// EntryURI is the client's URI of the analyzed document.
	EntryURI string

	// EntryVersion is the document version at analysis time, used to
	// detect stale snapshots when the document has been edited.
	EntryVersion int

	// Root is the root the load resolved imports against: a module root
	// directory, or the synthetic root of a block's load.
	Root string

	// Schema is the loaded schema. It is zero unless the load succeeded:
	// any error in Result means a zero Schema (the loader's all-or-nothing
	// contract). Warnings may still be present beside a real Schema.
	Schema schema.Schema

	// Result contains all diagnostics from analysis. The schema is
	// semantically valid when Result counts no Fatal or Error issue.
	Result diag.Result

	// Sources holds every overlay the analysis was given, as text the client
	// sent, and every other source the load read, whether or not it produced
	// a schema. Position conversion reads it.
	Sources *lsputil.Texts

	// LSPDiagnostics contains diagnostics converted to LSP protocol format,
	// ready for publishing via textDocument/publishDiagnostics.
	LSPDiagnostics []URIDiagnostic

	// SymbolsBySource maps each source file to its symbol index.
	// Includes the entry file and all transitively imported files.
	SymbolsBySource map[location.SourceID]*symbols.SymbolIndex

	// Imports lists the identity of every source in the import closure
	// (excluding the entry), sorted by its text. The dependency graph reads it.
	Imports []location.SourceID

	// holder maps each identity an open document held at this analysis to the
	// first opened of those documents: the one whose text the load read.
	holder map[location.SourceID]string

	// hostPaths holds the host path of every file-backed source the load read.
	hostPaths map[location.SourceID]string
}

// MayReadDocument reports whether this analysis may have read the text of the
// open document at uri: the document held the entry's identity or one in the
// import closure. An analysis that produced no schema knows no closure, so it
// may have read any document it held.
func (s *Snapshot) MayReadDocument(uri string) bool {
	if s == nil {
		return false
	}
	for id, holder := range s.holder {
		if holder == uri && (s.Schema.IsZero() || id == s.EntrySourceID || slices.Contains(s.Imports, id)) {
			return true
		}
	}
	return false
}

// DocumentURI returns the URI of the open document whose text this analysis
// read for id.
func (s *Snapshot) DocumentURI(id location.SourceID) (string, bool) {
	if s == nil {
		return "", false
	}
	uri, ok := s.holder[id]
	return uri, ok
}

// FileURI returns the URI of the file id was read from, written from the path
// the host spells, and false for a source the load read from no file. An
// identity's own text is never written as a URI: it is in NFC with forward
// slashes, and can name no file or another one.
func (s *Snapshot) FileURI(id location.SourceID) (string, bool) {
	if s == nil {
		return "", false
	}
	host, ok := s.hostPaths[id]
	if !ok {
		return "", false
	}
	return lsputil.PathToURI(host), true
}

// SourceURI returns the URI a location in id is reported under: the open
// document's that holds it, else its file's. It reports false when neither
// exists.
func (s *Snapshot) SourceURI(id location.SourceID) (string, bool) {
	if uri, ok := s.DocumentURI(id); ok {
		return uri, true
	}
	return s.FileURI(id)
}

// URIDiagnostic pairs a file URI with an LSP diagnostic for that file.
// This allows diagnostics to be grouped by URI for efficient publishing,
// since a single analysis may produce diagnostics across multiple files
// (e.g., errors in imported schemas).
type URIDiagnostic struct {
	// URI is the URI the diagnostic is published under: [Snapshot.SourceURI]
	// of the span's source, else the entry document's.
	URI string

	// Diagnostic is the LSP-formatted diagnostic with 0-based positions.
	Diagnostic protocol.Diagnostic
}

// SymbolIndexAt returns the symbol index for the given source ID.
func (s *Snapshot) SymbolIndexAt(sourceID location.SourceID) *symbols.SymbolIndex {
	if s == nil || s.SymbolsBySource == nil {
		return nil
	}
	return s.SymbolsBySource[sourceID]
}

// FindSymbolByName finds a symbol by name within a specific source.
func (s *Snapshot) FindSymbolByName(sourceID location.SourceID, name string, kind symbols.SymbolKind) *symbols.Symbol {
	return s.SymbolIndexAt(sourceID).FindByName(name, kind)
}

// ToSymbolView returns the subset of Snapshot fields needed by the symbols
// package for document symbol generation. This avoids manual field copying
// at call sites and breaks the import cycle (analysis imports symbols, so
// symbols cannot import analysis — SnapshotView is the adapter).
func (s *Snapshot) ToSymbolView() symbols.SnapshotView {
	return symbols.SnapshotView{
		EntryVersion:    s.EntryVersion,
		SymbolsBySource: s.SymbolsBySource,
		Sources:         s.Sources,
	}
}

// ResolveTypeReference resolves a type reference to its definition symbol.
// It handles both local and imported types, as well as datatype references.
func (s *Snapshot) ResolveTypeReference(ref *symbols.ReferenceSymbol, fromSourceID location.SourceID) *symbols.Symbol {
	if s == nil || ref == nil {
		return nil
	}

	// Determine the target symbol kind based on reference kind
	targetKind := symbols.SymbolType
	if ref.Kind == symbols.RefDataType {
		targetKind = symbols.SymbolDataType
	}

	// If qualified (e.g., "parts.Wheel"), resolve through import
	if ref.Qualifier != "" {
		return s.resolveQualifiedRef(ref, fromSourceID, targetKind)
	}

	// Local reference - look in the same source
	return s.FindSymbolByName(fromSourceID, ref.TargetName, targetKind)
}

// resolveQualifiedRef resolves a qualified reference like "parts.Wheel".
// The targetKind specifies whether to look for a type or datatype symbol.
func (s *Snapshot) resolveQualifiedRef(ref *symbols.ReferenceSymbol, fromSourceID location.SourceID, targetKind symbols.SymbolKind) *symbols.Symbol {
	// Find the import with the matching alias in the source file
	idx := s.SymbolIndexAt(fromSourceID)
	if idx == nil {
		return nil
	}

	// Find the import symbol with this alias
	var importSym *symbols.Symbol
	for i := range idx.Symbols {
		sym := &idx.Symbols[i]
		if sym.Kind == symbols.SymbolImport && sym.Name == ref.Qualifier {
			importSym = sym
			break
		}
	}

	if importSym == nil || importSym.Data == nil {
		return nil
	}

	// Get the resolved schema from the import
	imp, ok := importSym.Data.(schema.Import)
	if !ok {
		return nil
	}

	// Find the symbol in the imported schema
	targetSourceID := imp.Schema().SourceID()
	return s.FindSymbolByName(targetSourceID, ref.TargetName, targetKind)
}

// Analyzer wraps schema loading for LSP analysis.
type Analyzer struct {
	logger *slog.Logger
}

// NewAnalyzer creates a new analyzer.
// If logger is nil, slog.Default() is used.
func NewAnalyzer(logger *slog.Logger) *Analyzer {
	if logger == nil {
		logger = slog.Default()
	}
	return &Analyzer{
		logger: logger.With(slog.String("component", "analyzer")),
	}
}

// Analyze performs analysis on a schema file and returns a snapshot.
//
// The return values follow the standard entry point pattern:
//   - error != nil: the result holds a Fatal issue, such as an I/O failure, a
//     cancellation, input the load cannot begin from, or a header that does
//     not parse. The snapshot is still returned, with the diagnostics.
//   - error == nil and snapshot.Result counts an Error issue: Semantic
//     failure. The schema has parse or validation errors, but analysis
//     completed normally. The snapshot contains diagnostics describing the
//     issues.
//   - error == nil and snapshot.Result counts no Fatal or Error issue:
//     Success. The schema is valid. The snapshot may still contain warnings
//     (check Result.HasWarnings()).
//
// The load is configured by load.
//
// open lists every open document, first opened first, each resolved by the
// caller: Analyze resolves no path. Of the documents that hold one identity,
// the first is the source and takes precedence over the file on disk; a
// document with the zero ID is skipped. entry names the analyzed document, and
// its identity is one a document of open holds. Files not open are read from
// disk during import resolution, under a non-empty module root.
//
// The Analyzer creates its own [lsputil.Texts], registers each open source as
// text the client sent, and — after the load — registers every other source
// the load read as a file, whether or not the load produced a schema. The
// Texts is stored in the resulting [Snapshot] and is authoritative for
// position conversion and symbol indexing.
//
// The ctx parameter supports cancellation; if cancelled, Analyze returns the
// partial snapshot with an error.
func (a *Analyzer) Analyze(ctx context.Context, entry Document, open []Document, load Load) (*Snapshot, error) {
	moduleRoot := load.ModuleRoot
	a.logger.Debug(
		"starting analysis",
		slog.String("entry", entry.Key),
		slog.String("module_root", moduleRoot),
		slog.Int("open_count", len(open)),
	)

	snapshot := newSnapshot(entry, open)
	snapshot.Root = moduleRoot

	sources := make(map[string][]byte, len(snapshot.holder))
	for _, doc := range open {
		// A later twin of its identity, or a refused document, whose zero
		// identity no document holds.
		if doc.ID.IsZero() || snapshot.holder[doc.ID] != doc.URI {
			continue
		}
		sources[doc.Key] = doc.Text
		if err := snapshot.Sources.Register(doc.ID, doc.Text); err != nil {
			a.logger.Warn(
				"failed to register source",
				slog.String("uri", doc.URI),
				slog.Any("error", err),
			)
		}
	}

	// Perform the load with explicit entry path.
	// This ensures the correct document is analyzed even when multiple
	// documents are open. The analysis keeps the load's warnings and failures
	// in one collector under one cap.
	var loaded schema.Sources
	collected := diag.NewCollector(analysisIssueLimit)
	opts := []schema.Option{
		loadopt.CaptureSources[schema.Option](&loaded),
		loadopt.CaptureHostPaths[schema.Option](&snapshot.hostPaths),
		schema.WithWarnings(collected.Collect),
		loadopt.WithImportsAllowed[schema.Option](!load.NoImports),
	}
	switch {
	case load.SyntheticRoot != "":
		opts = append(opts, schema.WithSyntheticRoot(load.SyntheticRoot))
	case load.Origin != "" || moduleRoot != "":
		opts = append(opts, loadopt.ModuleRoot[schema.Option](moduleRoot, cmp.Or(load.Origin, diag.ModuleRootExplicit)))
	default:
		opts = append(opts, schema.WithModuleRoot(moduleRoot))
	}
	schemaResult, loadErr := schema.LoadSourcesWithEntry(ctx, sources, entry.Key, opts...)
	// The load takes every option given here, so its error is a
	// *diag.ResultError or nil.
	if re, ok := errors.AsType[*diag.ResultError](loadErr); ok {
		collected.Merge(re.Result)
	}
	diagResult := collected.Result()
	snapshot.Schema, snapshot.Result = schemaResult, diagResult
	if !schemaResult.IsZero() {
		// The root as the loader resolved it, the spelling its identities share.
		snapshot.Root = schemaResult.ModuleRoot()
	}

	// The loader resolved the entry's key again, a moment after the caller
	// did. Where a link moved between the two, the schema's identity is the
	// one its symbols, its spans and its text are filed under.
	if !schemaResult.IsZero() && schemaResult.SourceID() != snapshot.EntrySourceID {
		snapshot.EntrySourceID = schemaResult.SourceID()
		snapshot.holder[snapshot.EntrySourceID] = entry.URI
	}

	// Register every source the load read beyond the open documents: imports
	// resolved from disk, which position conversion and symbol indexing
	// need. The capture holds them for a load that produced no schema too,
	// and a diagnostic in such a file converts from its content like any
	// other. An open document is already registered and keeps its origin.
	for _, id := range loaded.SourceIDs() {
		content, ok := loaded.ContentBySource(id)
		if !ok {
			continue
		}
		if err := snapshot.Sources.RegisterFile(id, content); err != nil {
			a.logger.Warn(
				"failed to register loaded source",
				slog.String("source", id.String()),
				slog.Any("error", err),
			)
		}
	}

	// Diagnostics past the collector's issue limit are dropped before they
	// reach the editor; the drop is only observable server-side, so log it.
	if diagResult.LimitReached() {
		a.logger.Warn(
			"diagnostics truncated at issue limit",
			slog.String("entry", entry.Key),
			slog.Int("dropped", diagResult.DroppedCount()),
		)
	}

	snapshot.LSPDiagnostics = snapshot.convertDiagnostics()

	if diagResult.HasFatal() {
		a.logger.Warn(
			"load failed with fatal diagnostics",
			slog.String("entry", entry.Key),
		)
		return snapshot, errors.New("load schema: fatal diagnostics")
	}

	// Build symbol indices for navigation
	if !schemaResult.IsZero() {
		seenSymbols := make(map[location.SourceID]struct{})
		a.buildSymbolIndices(snapshot, schemaResult, seenSymbols)

		snapshot.Imports = importClosure(schemaResult, make(map[location.SourceID]struct{}))
		slices.SortFunc(snapshot.Imports, func(a, b location.SourceID) int { return cmp.Compare(a.String(), b.String()) })
	}

	counts := diagResult.SeverityCounts()
	a.logger.Debug(
		"analysis complete",
		slog.String("entry", entry.Key),
		slog.Bool("ok", counts.Fatal+counts.Errors == 0),
		slog.Int("issues", diagResult.Len()),
	)

	return snapshot, nil
}

// Load configures the load of one analysis.
type Load struct {
	// ModuleRoot is the root module-style imports resolve against; "" sets none.
	ModuleRoot string
	// SyntheticRoot, when not "", loads every open document under that
	// synthetic root in place of ModuleRoot: each Key is a key under it, and
	// no source is read from disk.
	SyntheticRoot string
	// Origin is where ModuleRoot came from, one of diag's ModuleRoot values, as
	// moduleroot.Resolve gave it; "" reads as explicit. The load states it in
	// every import diagnostic, and opens an explicit root before it reads a
	// source, as the command line opens a root the operator gave.
	Origin string
	// NoImports refuses every import declaration with one E_IMPORT_NOT_ALLOWED.
	NoImports bool
}

// newSnapshot returns the snapshot of an analysis of entry among open, before
// anything is loaded.
func newSnapshot(entry Document, open []Document) *Snapshot {
	snapshot := &Snapshot{
		CreatedAt:       time.Now(),
		EntrySourceID:   entry.ID,
		EntryURI:        entry.URI,
		Sources:         lsputil.NewTexts(),
		SymbolsBySource: make(map[location.SourceID]*symbols.SymbolIndex),
		holder:          make(map[location.SourceID]string, len(open)),
	}
	for _, doc := range open {
		if _, held := snapshot.holder[doc.ID]; !held && !doc.ID.IsZero() {
			snapshot.holder[doc.ID] = doc.URI
		}
	}
	return snapshot
}

// SnapshotForResult builds a snapshot from diagnostics alone, for a document
// the workspace could not load at all.
//
// It exists for the failures that happen BEFORE a load: the document's path
// or the module root could not be resolved, so there is nothing to hand
// LoadSourcesWithEntry. The diagnostic still belongs on the document, and this
// is what puts it there — a snapshot with a zero schema and no symbols, whose
// diagnostics convert as Analyze's do, so a span-less issue lands at the entry
// document's first position, under the entry document's URI.
//
// The contract is Analyze's, deliberately: an error is returned only when the
// result carries a Fatal issue, so an Error-severity finding publishes through
// the caller's normal success path with no "analysis failed" log line.
//
// The analyzer stays root-agnostic. Resolving the root is the workspace's job,
// and this method takes the result of that failure rather than repeating it.
func (a *Analyzer) SnapshotForResult(entry Document, open []Document, result diag.Result) (*Snapshot, error) {
	snapshot := newSnapshot(entry, open)
	snapshot.Result = result
	snapshot.LSPDiagnostics = snapshot.convertDiagnostics()

	if result.HasFatal() {
		return snapshot, errors.New("load schema: fatal diagnostics")
	}
	return snapshot, nil
}

// buildSymbolIndices builds symbol indices for the schema and its imports.
// The seen map visits each schema of the closure once: every path through
// stacked diamond imports would otherwise cost 2^levels visits.
func (a *Analyzer) buildSymbolIndices(snapshot *Snapshot, s schema.Schema, seen map[location.SourceID]struct{}) {
	sourceID := s.SourceID()

	if _, ok := seen[sourceID]; ok {
		return
	}
	seen[sourceID] = struct{}{}

	snapshot.SymbolsBySource[sourceID] = symbols.BuildSymbolIndex(s)

	// Build indices for imported schemas
	for imp := range s.Imports() {
		a.buildSymbolIndices(snapshot, imp.Schema(), seen)
	}
}

// importClosure collects the identity of every schema in s's import closure,
// each once.
func importClosure(s schema.Schema, seen map[location.SourceID]struct{}) []location.SourceID {
	var ids []location.SourceID
	for imp := range s.Imports() {
		resolved := imp.Schema()
		id := resolved.SourceID()
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
		ids = append(ids, importClosure(resolved, seen)...)
	}
	return ids
}

// convertDiagnostics converts the snapshot's result to LSP diagnostics.
func (s *Snapshot) convertDiagnostics() []URIDiagnostic {
	var uriDiags []URIDiagnostic

	for issue := range s.Result.Issues() {
		span := issue.Span()
		var diagRange protocol.Range
		var relatedInfo []protocol.DiagnosticRelatedInformation

		uri, placed := "", false
		if !span.IsZero() {
			uri, placed = s.SourceURI(span.Source)
		}
		// A related location keeps its own place, whether or not the issue has
		// one.
		relatedInfo = s.convertRelatedInfo(issue.Related())
		if placed {
			diagRange = lsputil.SpanToProtocolRange(s.Sources, span)
		} else {
			// A span-less issue (a file not found, an I/O error, a refused
			// path), and one in a source with neither an open document nor a
			// file, is the entry's: it goes to the entry document's own URI at
			// position 0:0, with no path turned into a URI on the way.
			uri = s.EntryURI
			diagRange = protocol.Range{
				Start: protocol.Position{Line: 0, Character: 0},
				End:   protocol.Position{Line: 0, Character: 0},
			}
		}

		src := diagnosticSource
		uriDiags = append(uriDiags, URIDiagnostic{
			URI: uri,
			Diagnostic: protocol.Diagnostic{
				Range:              diagRange,
				Severity:           convertSeverity(issue.Severity()),
				Code:               &protocol.IntegerOrString{Value: issue.Code().String()},
				Source:             &src,
				Message:            issue.Message(),
				RelatedInformation: relatedInfo,
			},
		})
	}

	return uriDiags
}

// convertSeverity converts a yammm diagnostic severity to an LSP protocol severity.
func convertSeverity(sev diag.Severity) *protocol.DiagnosticSeverity {
	var s protocol.DiagnosticSeverity
	switch sev {
	case diag.Fatal, diag.Error:
		s = protocol.DiagnosticSeverityError
	case diag.Warning:
		s = protocol.DiagnosticSeverityWarning
	case diag.Info:
		s = protocol.DiagnosticSeverityInformation
	case diag.Hint:
		s = protocol.DiagnosticSeverityHint
	default:
		s = protocol.DiagnosticSeverityError
	}
	return &s
}

// convertRelatedInfo converts diag.RelatedInfo to LSP DiagnosticRelatedInformation.
// A location in a source with no URI is left out.
func (s *Snapshot) convertRelatedInfo(related []diag.RelatedInfo) []protocol.DiagnosticRelatedInformation {
	if len(related) == 0 {
		return nil
	}

	result := make([]protocol.DiagnosticRelatedInformation, 0, len(related))
	for _, rel := range related {
		if rel.Span.IsZero() || !rel.Span.Start.IsValid() {
			continue
		}
		uri, ok := s.SourceURI(rel.Span.Source)
		if !ok {
			continue
		}
		result = append(result, protocol.DiagnosticRelatedInformation{
			Location: protocol.Location{
				URI:   uri,
				Range: lsputil.SpanToProtocolRange(s.Sources, rel.Span),
			},
			Message: rel.Message,
		})
	}

	if len(result) == 0 {
		return nil
	}
	return result
}
