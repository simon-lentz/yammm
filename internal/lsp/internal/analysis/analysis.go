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

const diagnosticSource = "yammm"

// analysisIssueLimit is the most issues one analysis publishes. Past it the collector keeps the most severe.
const analysisIssueLimit = 100

// Document is one open document, or one markdown block, as the caller of an analysis resolved it.
type Document struct {
	// URI is the client's URI of the document the source is in.
	URI string

	// ID is the identity the loader derives from Key. The zero ID is a document the resolver refused, which
	// no load reads.
	ID location.SourceID

	// Key is the source's host path, which the loader resolves again, or a block's key under the synthetic
	// root.
	Key string

	Text []byte
}

// Snapshot is the analysis result for a single entry file. Once the workspace publishes it, nothing changes
// it.
type Snapshot struct {
	CreatedAt time.Time

	// EntrySourceID is the entry's identity as this analysis resolved it, zero for a document the resolver
	// refused.
	EntrySourceID location.SourceID

	// EntryURI is the client's URI of the analyzed document.
	EntryURI string

	// EntryVersion is the document version at analysis time, which a later edit outdates.
	EntryVersion int

	// Root is the root the load resolved imports against: a module root directory, or the synthetic root of a
	// block's load.
	Root string

	// Schema is the loaded schema, zero unless the load succeeded.
	Schema schema.Schema

	// Result holds all diagnostics from analysis.
	Result diag.Result

	// Sources holds every overlay the analysis was given and every other source the load read, whether or not
	// it produced a schema.
	Sources *lsputil.Texts

	// LSPDiagnostics is Result in the protocol's form.
	LSPDiagnostics []URIDiagnostic

	// SymbolsBySource holds the symbol index of the entry and of each transitively imported file.
	SymbolsBySource map[location.SourceID]*symbols.SymbolIndex

	// Imports lists the identity of every source in the import closure, the entry excluded, sorted by its
	// text.
	Imports []location.SourceID

	// holder maps each identity an open document held to the first opened of those documents, whose text the
	// load read.
	holder map[location.SourceID]string

	// hostPaths holds the host path of every file-backed source the load read.
	hostPaths map[location.SourceID]string
}

// MayReadDocument reports whether this analysis may have read the text of the open document at uri. An
// analysis that produced no schema knows no import closure, so it may have read any document it held.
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

// DocumentURI returns the URI of the open document whose text this analysis read for id.
func (s *Snapshot) DocumentURI(id location.SourceID) (string, bool) {
	if s == nil {
		return "", false
	}
	uri, ok := s.holder[id]
	return uri, ok
}

// FileURI returns the URI of the file id was read from, and false for a source the load read from no file. It
// is written from the host's path, since an identity's own text is in NFC and can name no file or another
// one.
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

// SourceURI returns the URI a location in id is reported under: that of the open document that holds it, else
// its file's. It reports false when neither exists.
func (s *Snapshot) SourceURI(id location.SourceID) (string, bool) {
	if uri, ok := s.DocumentURI(id); ok {
		return uri, true
	}
	return s.FileURI(id)
}

// URIDiagnostic is an LSP diagnostic and the URI it is published under: its source's [Snapshot.SourceURI],
// else the entry document's.
type URIDiagnostic struct {
	URI string

	Diagnostic protocol.Diagnostic
}

// SymbolIndexAt returns the symbol index for the given source ID, or nil.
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

// ToSymbolView returns the fields the symbols package reads. That package cannot import this one, which
// imports it.
func (s *Snapshot) ToSymbolView() symbols.SnapshotView {
	return symbols.SnapshotView{
		EntryVersion:    s.EntryVersion,
		SymbolsBySource: s.SymbolsBySource,
		Sources:         s.Sources,
	}
}

// ResolveTypeReference resolves a type or datatype reference, local or imported, to its definition symbol, or
// nil.
func (s *Snapshot) ResolveTypeReference(ref *symbols.ReferenceSymbol, fromSourceID location.SourceID) *symbols.Symbol {
	if s == nil || ref == nil {
		return nil
	}

	targetKind := symbols.SymbolType
	if ref.Kind == symbols.RefDataType {
		targetKind = symbols.SymbolDataType
	}

	if ref.Qualifier != "" {
		return s.resolveQualifiedRef(ref, fromSourceID, targetKind)
	}

	return s.FindSymbolByName(fromSourceID, ref.TargetName, targetKind)
}

// resolveQualifiedRef resolves a reference like "parts.Wheel" through the import of that alias in the source
// file.
func (s *Snapshot) resolveQualifiedRef(ref *symbols.ReferenceSymbol, fromSourceID location.SourceID, targetKind symbols.SymbolKind) *symbols.Symbol {
	idx := s.SymbolIndexAt(fromSourceID)
	if idx == nil {
		return nil
	}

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

	imp, ok := importSym.Data.(schema.Import)
	if !ok {
		return nil
	}

	targetSourceID := imp.Schema().SourceID()
	return s.FindSymbolByName(targetSourceID, ref.TargetName, targetKind)
}

// Analyzer wraps schema loading for LSP analysis.
type Analyzer struct {
	logger *slog.Logger
}

// NewAnalyzer creates an analyzer. A nil logger means slog.Default().
func NewAnalyzer(logger *slog.Logger) *Analyzer {
	if logger == nil {
		logger = slog.Default()
	}
	return &Analyzer{
		logger: logger.With(slog.String("component", "analyzer")),
	}
}

// Analyze loads entry under load and returns a snapshot, also beside an error. The error is not nil only when
// the result holds a Fatal issue, such as a cancellation, so a schema with Error issues returns nil. open
// lists every open document, first opened first, each resolved by the caller, and entry's identity is one a
// document of open holds. Of the documents that hold one identity the first is the source, over the file on
// disk, and one with the zero ID is skipped.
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
		// A later twin of its identity, or a refused document.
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

	// The load's warnings and failures share one collector under one cap.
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
	// The load takes every option given here, so its error is a *diag.ResultError or nil.
	if re, ok := errors.AsType[*diag.ResultError](loadErr); ok {
		collected.Merge(re.Result)
	}
	diagResult := collected.Result()
	snapshot.Schema, snapshot.Result = schemaResult, diagResult
	if !schemaResult.IsZero() {
		// The root as the loader resolved it, the spelling its identities share.
		snapshot.Root = schemaResult.ModuleRoot()
	}

	// The loader resolved the entry's key again. When a link moved in between, the symbols, spans and text
	// are filed under the schema's identity.
	if !schemaResult.IsZero() && schemaResult.SourceID() != snapshot.EntrySourceID {
		snapshot.EntrySourceID = schemaResult.SourceID()
		snapshot.holder[snapshot.EntrySourceID] = entry.URI
	}

	// A load that produced no schema has sources too, and a diagnostic in one needs its content. An open
	// document is already registered and keeps its origin.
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

	// The editor cannot see that issues were dropped at the limit.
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
	// SyntheticRoot, when not "", loads every open document under that synthetic root in place of ModuleRoot,
	// and no source is read from disk.
	SyntheticRoot string
	// Origin is where ModuleRoot came from, one of diag's ModuleRoot values; "" reads as explicit. The load
	// opens an explicit root before it reads a source.
	Origin string
	// NoImports refuses every import declaration with one E_IMPORT_NOT_ALLOWED.
	NoImports bool
}

// newSnapshot returns the snapshot of an analysis of entry among open, before anything is loaded.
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

// SnapshotForResult builds a snapshot from diagnostics alone, for a document whose path or module root did
// not resolve. The snapshot has no schema and no symbols. As for [Analyzer.Analyze], the error is not nil
// only when result holds a Fatal issue.
func (a *Analyzer) SnapshotForResult(entry Document, open []Document, result diag.Result) (*Snapshot, error) {
	snapshot := newSnapshot(entry, open)
	snapshot.Result = result
	snapshot.LSPDiagnostics = snapshot.convertDiagnostics()

	if result.HasFatal() {
		return snapshot, errors.New("load schema: fatal diagnostics")
	}
	return snapshot, nil
}

// buildSymbolIndices builds symbol indices for the schema and its imports. seen visits each schema once,
// since every path through stacked diamond imports would cost 2^levels visits.
func (a *Analyzer) buildSymbolIndices(snapshot *Snapshot, s schema.Schema, seen map[location.SourceID]struct{}) {
	sourceID := s.SourceID()

	if _, ok := seen[sourceID]; ok {
		return
	}
	seen[sourceID] = struct{}{}

	snapshot.SymbolsBySource[sourceID] = symbols.BuildSymbolIndex(s)

	for imp := range s.Imports() {
		a.buildSymbolIndices(snapshot, imp.Schema(), seen)
	}
}

// importClosure collects the identity of every schema in s's import closure, each once.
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
		relatedInfo = s.convertRelatedInfo(issue.Related())
		if placed {
			diagRange = lsputil.SpanToProtocolRange(s.Sources, span)
		} else {
			// An issue with no span, or in a source with no URI, is shown at the entry document's start.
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

// convertRelatedInfo converts related locations to the protocol's form. A location in a source with no URI is
// left out.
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
