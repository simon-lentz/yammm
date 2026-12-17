// Package analysis wraps schema loading and validation for LSP analysis snapshots.
package analysis

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/simon-lentz/yammm/internal/hostpath"
	"github.com/simon-lentz/yammm/internal/loadopt"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"

	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/symbols"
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

	// SymbolsBySource holds the symbol index of every source the load read, whether or not it loaded.
	SymbolsBySource map[location.SourceID]*symbols.SymbolIndex

	// holder maps each identity an open document held to the first opened of those documents, whose text the
	// load read.
	holder map[location.SourceID]string

	// read holds every source the load parsed or an import named.
	read map[location.SourceID]loadopt.Read
}

// Reads reports whether the load parsed the source id or an import named it.
func (s *Snapshot) Reads(id location.SourceID) bool {
	_, ok := s.read[id]
	return ok
}

// ReadsDocument reports whether the load parsed the text of the open document at uri.
func (s *Snapshot) ReadsDocument(uri string) bool {
	for id := range s.read {
		if s.holder[id] == uri {
			return true
		}
	}
	return false
}

// ReadsDisk reports whether the load parsed or an import named a source no open document held.
func (s *Snapshot) ReadsDisk() bool {
	for id := range s.read {
		if _, held := s.holder[id]; !held {
			return true
		}
	}
	return false
}

// FileChange is a changed path as [Snapshot.ReadsFile] judges it, resolved once for every snapshot.
type FileChange struct {
	path, host string
	id         location.SourceID
	unknown    bool // the path no longer resolves, or is a link
}

// NewFileChange resolves path as it is after the change.
func NewFileChange(path string) FileChange {
	c := FileChange{path: filepath.Clean(path)}
	host, err := hostpath.Resolve(path)
	info, lerr := os.Lstat(path)
	c.unknown = err != nil || lerr != nil || info.Mode()&fs.ModeSymlink != 0
	if !c.unknown {
		c.host = host
		c.id, _ = location.SourceIDFromPath(host) //nolint:errcheck // a path that names no source matches by its paths alone
	}
	return c
}

// ReadsFile reports whether c can change a source the load read from disk: one the changed path names or
// holds, by its host path or by a path an import named it by. A path that no longer resolves, or that is a
// link, matches every source read from disk, since what it named before the change is unknown.
func (s *Snapshot) ReadsFile(c FileChange) bool {
	under := func(p string) bool { return within(p, c.path) || within(p, c.host) }
	for id, r := range s.read {
		if _, held := s.holder[id]; held {
			continue
		}
		if c.unknown || (!c.id.IsZero() && id == c.id) || under(r.Host) || slices.ContainsFunc(r.Paths, under) {
			return true
		}
	}
	return false
}

// within reports whether p is dir or lies beneath it.
func within(p, dir string) bool {
	return p != "" && dir != "" && (p == dir || strings.HasPrefix(p, dir+string(filepath.Separator)))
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
	host := s.read[id].Host
	if host == "" {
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

// URIDiagnostic is an LSP diagnostic, the source it is in and the URI it is published under: its source's
// [Snapshot.SourceURI]. A diagnostic with no span or in a source with no URI is in the entry.
type URIDiagnostic struct {
	// Source is the zero ID for a diagnostic in an entry the resolver refused.
	Source location.SourceID
	URI    string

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
		loadopt.CaptureRead[schema.Option](&snapshot.read),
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

	loadedByID := make(map[location.SourceID]schema.Schema)
	if !schemaResult.IsZero() {
		closure(schemaResult, loadedByID)
	}
	for id := range snapshot.read {
		if content, ok := loaded.ContentBySource(id); ok {
			snapshot.SymbolsBySource[id] = symbols.NewIndex(content, id, loadedByID[id])
		}
	}
	snapshot.indexEntry(entry)

	if diagResult.HasFatal() {
		a.logger.Warn(
			"load failed with fatal diagnostics",
			slog.String("entry", entry.Key),
		)
		return snapshot, errors.New("load schema: fatal diagnostics")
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
	if !entry.ID.IsZero() {
		_ = snapshot.Sources.Register(entry.ID, entry.Text) //nolint:errcheck // a fresh registry refuses no source
		snapshot.indexEntry(entry)
	}

	if result.HasFatal() {
		return snapshot, errors.New("load schema: fatal diagnostics")
	}
	return snapshot, nil
}

// indexEntry indexes the entry's open text when no load read it, so its outline survives a refused load.
func (s *Snapshot) indexEntry(entry Document) {
	if _, ok := s.SymbolsBySource[s.EntrySourceID]; !ok && s.EntrySourceID == entry.ID && !entry.ID.IsZero() {
		s.SymbolsBySource[entry.ID] = symbols.NewIndex(entry.Text, entry.ID, schema.Schema{})
	}
}

// closure adds s and every schema it imports, at any depth, to byID, each once.
func closure(s schema.Schema, byID map[location.SourceID]schema.Schema) {
	if _, seen := byID[s.SourceID()]; seen {
		return
	}
	byID[s.SourceID()] = s
	for imp := range s.Imports() {
		closure(imp.Schema(), byID)
	}
}

func (s *Snapshot) convertDiagnostics() []URIDiagnostic {
	var uriDiags []URIDiagnostic

	for issue := range s.Result.Issues() {
		span := issue.Span()
		var diagRange protocol.Range
		var relatedInfo []protocol.DiagnosticRelatedInformation

		source, uri, placed := span.Source, "", false
		if !span.IsZero() {
			uri, placed = s.SourceURI(span.Source)
		}
		relatedInfo = s.convertRelatedInfo(issue.Related())
		if placed {
			diagRange = lsputil.SpanToProtocolRange(s.Sources, span)
		} else {
			// An issue with no span, or in a source with no URI, is shown at the entry document's start.
			source, uri = s.EntrySourceID, s.EntryURI
			if held, ok := s.DocumentURI(source); ok {
				uri = held
			}
			diagRange = protocol.Range{
				Start: protocol.Position{Line: 0, Character: 0},
				End:   protocol.Position{Line: 0, Character: 0},
			}
		}

		src := diagnosticSource
		uriDiags = append(uriDiags, URIDiagnostic{
			Source: source,
			URI:    uri,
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
