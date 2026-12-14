package workspace

import (
	"context"
	"errors"
	"log/slog"

	"github.com/simon-lentz/yammm/internal/lsp/internal/protocol"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/location"

	"github.com/simon-lentz/yammm/diag"

	"github.com/simon-lentz/yammm/internal/lsp/internal/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/internal/docstate"
	"github.com/simon-lentz/yammm/internal/lsp/internal/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/internal/markdown"
)

func (w *Workspace) markdownDocumentOpened(uri string, version int, text string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.markdownDocs[uri] = &markdownDocument{
		URI:     uri,
		Version: version,
		Text:    docstate.NormalizeLineEndings(text),
	}
}

// markdownDocumentChanged replaces an open document's text and version, and ignores a version no later than
// the current one unless either is 0. The blocks stay those of the last analysis.
func (w *Workspace) markdownDocumentChanged(uri string, version int, text string) {
	w.mu.Lock()
	defer w.mu.Unlock()

	md := w.markdownDocs[uri]
	if md == nil {
		return
	}

	if version != 0 && md.Version != 0 && version <= md.Version {
		w.logger.Debug(
			"ignoring stale markdown document change",
			slog.String("uri", uri),
			slog.Int("incoming_version", version),
			slog.Int("current_version", md.Version),
		)
		return
	}
	md.Version = version
	md.Text = docstate.NormalizeLineEndings(text)
}

func (w *Workspace) markdownDocumentClosed(uri string) {
	w.mu.Lock()
	delete(w.markdownDocs, uri)

	hadPublished := w.mapper.publishedByEntry[uri] != nil
	delete(w.mapper.publishedByEntry, uri)
	w.mu.Unlock()

	if hadPublished {
		w.publishDiagnostics(uri, nil, nil)
	}
	w.clearDiagHash(uri)

	w.cancelPendingAnalysis(uri)
}

// GetMarkdownDocumentSnapshot returns a copy of the document's state, or nil if it is not open.
func (w *Workspace) GetMarkdownDocumentSnapshot(uri string) *MarkdownDocumentSnapshot {
	w.mu.RLock()
	defer w.mu.RUnlock()

	md := w.markdownDocs[uri]
	if md == nil {
		return nil
	}

	blocks := make([]markdown.CodeBlock, len(md.Blocks))
	copy(blocks, md.Blocks)

	snapshots := make([]*analysis.Snapshot, len(md.Snapshots))
	copy(snapshots, md.Snapshots)

	return &MarkdownDocumentSnapshot{
		URI:       md.URI,
		Version:   md.Version,
		Blocks:    blocks,
		Snapshots: snapshots,
	}
}

func (w *Workspace) scheduleMarkdownAnalysis(uri string) {
	w.sched.schedule(uri, w.AnalyzeMarkdownAndPublish)
}

// AnalyzeMarkdownAndPublish analyzes a markdown document's code blocks and publishes the diagnostics. It
// publishes nothing when analyzeCtx is cancelled or the document moved to another version meanwhile.
func (w *Workspace) AnalyzeMarkdownAndPublish(analyzeCtx context.Context, uri string) {
	if run, ok := w.analyzeMarkdown(analyzeCtx, uri); ok {
		w.publishMarkdownAnalysis(uri, run)
	}
}

// markdownAnalysis is one analysis of a markdown document at the version it read. A document at a path the
// resolver refuses has no blocks and a refusal.
type markdownAnalysis struct {
	entryVersion int
	blocks       []markdown.CodeBlock
	snapshots    []*analysis.Snapshot
	refusal      *analysis.Snapshot
}

// analyzeMarkdown analyzes the document's current code blocks. It reports false when the document is not open
// or analyzeCtx was cancelled.
func (w *Workspace) analyzeMarkdown(analyzeCtx context.Context, uri string) (markdownAnalysis, bool) {
	w.mu.RLock()
	md := w.markdownDocs[uri]
	if md == nil {
		w.mu.RUnlock()
		return markdownAnalysis{}, false
	}
	text := md.Text
	entryVersion := md.Version
	w.mu.RUnlock()

	blocks := markdown.ExtractCodeBlocks(text)

	// A block's identity asks nothing of the disk, but a document at a path the resolver refuses is shown the
	// refusal.
	path, err := lsputil.URIToPath(uri)
	if err == nil {
		_, _, err = location.ResolveSourcePath(path)
	}
	if err != nil {
		result := diag.NewCollector(diag.NoLimit)
		result.Collect(moduleroot.Issue(err))
		// The refusal is Fatal, so the snapshot always comes with an error.
		refusal, fatal := w.sched.analyzer.SnapshotForResult(analysis.Document{URI: uri}, nil, result.Result())
		w.logger.Debug("markdown document refused", slog.String("uri", uri), slog.Any("error", errors.Join(err, fatal)))
		return markdownAnalysis{entryVersion: entryVersion, refusal: refusal}, true
	}

	validBlocks := make([]markdown.CodeBlock, 0, len(blocks))
	for i, block := range blocks {
		block.SourceID, block.SourceKey = markdown.VirtualSourceID(i)
		validBlocks = append(validBlocks, block)
	}

	const snippetPrefix = "schema \"snippet\"\n"
	for i := range validBlocks {
		if !markdown.HasSchemaDeclaration(validBlocks[i].Content) {
			validBlocks[i].Content = snippetPrefix + validBlocks[i].Content
			validBlocks[i].PrefixLines = 1
		}
	}

	snapshots := make([]*analysis.Snapshot, len(validBlocks))
	for i, block := range validBlocks {
		doc := analysis.Document{URI: uri, ID: block.SourceID, Key: block.SourceKey, Text: []byte(block.Content)}
		snapshot, err := w.sched.analyzer.Analyze(analyzeCtx, doc, []analysis.Document{doc},
			analysis.Load{SyntheticRoot: markdown.SyntheticRoot, NoImports: true})
		if err != nil {
			w.logger.Warn("markdown block analysis failed",
				slog.String("uri", uri), slog.Int("block", i), slog.Any("error", err))
		}
		snapshots[i] = snapshot
	}

	if analyzeCtx.Err() != nil {
		w.logger.Debug(
			"markdown analysis cancelled",
			slog.String("uri", uri),
			slog.Any("error", analyzeCtx.Err()),
		)
		return markdownAnalysis{}, false
	}
	return markdownAnalysis{entryVersion: entryVersion, blocks: validBlocks, snapshots: snapshots}, true
}

// publishMarkdownAnalysis stores and publishes run unless the document moved past the version run read.
func (w *Workspace) publishMarkdownAnalysis(uri string, run markdownAnalysis) {
	validBlocks, snapshots := run.blocks, run.snapshots

	w.mu.Lock()
	md := w.markdownDocs[uri]
	if md == nil || md.Version != run.entryVersion {
		w.mu.Unlock()
		w.logger.Debug("skipping stale markdown analysis results", slog.String("uri", uri))
		return
	}
	md.Blocks = validBlocks
	md.Snapshots = snapshots

	snap := &MarkdownDocumentSnapshot{
		URI:       md.URI,
		Version:   md.Version,
		Blocks:    make([]markdown.CodeBlock, len(validBlocks)),
		Snapshots: make([]*analysis.Snapshot, len(snapshots)),
	}
	copy(snap.Blocks, validBlocks)
	copy(snap.Snapshots, snapshots)
	w.mu.Unlock()

	if run.refusal != nil {
		w.publishRefusedMarkdown(snap, run.refusal)
		return
	}
	w.publishMarkdownDiagnostics(snap)
}

// publishRefusedMarkdown publishes the refusal of a markdown document's path alone, in place of every
// diagnostic published for the document before.
func (w *Workspace) publishRefusedMarkdown(snap *MarkdownDocumentSnapshot, refusal *analysis.Snapshot) {
	diagnostics := make([]protocol.Diagnostic, 0, len(refusal.LSPDiagnostics))
	for _, d := range refusal.LSPDiagnostics {
		diagnostics = append(diagnostics, d.Diagnostic)
	}
	w.mu.Lock()
	w.mapper.publishedByEntry[snap.URI] = map[string]struct{}{snap.URI: {}}
	w.mu.Unlock()
	v := protocol.Integer(snap.Version) //nolint:gosec // LSP version fits int32
	w.publishDiagnostics(snap.URI, &v, diagnostics)
}

// publishMarkdownDiagnostics publishes the diagnostics of every block at their positions in the markdown
// document.
func (w *Workspace) publishMarkdownDiagnostics(snap *MarkdownDocumentSnapshot) {
	var allDiagnostics []protocol.Diagnostic

	for i, snapshot := range snap.Snapshots {
		if snapshot == nil {
			continue
		}

		for _, uriDiag := range snapshot.LSPDiagnostics {
			d := uriDiag.Diagnostic

			// The reader sees no synthetic prefix.
			if int(d.Range.Start.Line) < snap.Blocks[i].PrefixLines {
				continue
			}

			// A block's imports are never processed, so a fault in declaring one is no error in the example.
			if d.Code != nil {
				if codeVal, ok := d.Code.Value.(string); ok && isImportDeclarationCode(codeVal) {
					hint := protocol.DiagnosticSeverityHint
					d.Severity = &hint
				}
			}

			startLine, startChar := snap.BlockPositionToMarkdown(i,
				int(d.Range.Start.Line), int(d.Range.Start.Character))
			endLine, endChar := snap.BlockPositionToMarkdown(i,
				int(d.Range.End.Line), int(d.Range.End.Character))

			d.Range = protocol.Range{
				Start: protocol.Position{
					Line:      lsputil.ToUInteger(startLine),
					Character: lsputil.ToUInteger(startChar),
				},
				End: protocol.Position{
					Line:      lsputil.ToUInteger(endLine),
					Character: lsputil.ToUInteger(endChar),
				},
			}

			// A block's analysis reads no other source.
			if len(d.RelatedInformation) > 0 {
				var remapped []protocol.DiagnosticRelatedInformation
				for _, rel := range d.RelatedInformation {
					if rel.Location.URI != snap.URI {
						w.logger.Warn("related info URI is not the markdown document's; skipping remap",
							slog.String("expected", snap.URI), slog.String("got", rel.Location.URI))
						remapped = append(remapped, rel)
						continue
					}

					relStartLine, relStartChar := snap.BlockPositionToMarkdown(i,
						int(rel.Location.Range.Start.Line), int(rel.Location.Range.Start.Character))
					relEndLine, relEndChar := snap.BlockPositionToMarkdown(i,
						int(rel.Location.Range.End.Line), int(rel.Location.Range.End.Character))

					remapped = append(remapped, protocol.DiagnosticRelatedInformation{
						Location: protocol.Location{
							URI: snap.URI,
							Range: protocol.Range{
								Start: protocol.Position{
									Line:      lsputil.ToUInteger(relStartLine),
									Character: lsputil.ToUInteger(relStartChar),
								},
								End: protocol.Position{
									Line:      lsputil.ToUInteger(relEndLine),
									Character: lsputil.ToUInteger(relEndChar),
								},
							},
						},
						Message: rel.Message,
					})
				}
				d.RelatedInformation = remapped
			}

			allDiagnostics = append(allDiagnostics, d)
		}
	}

	w.mu.Lock()
	w.mapper.publishedByEntry[snap.URI] = map[string]struct{}{snap.URI: {}}
	w.mu.Unlock()

	v := protocol.Integer(snap.Version) //nolint:gosec // LSP version fits int32
	w.publishDiagnostics(snap.URI, &v, allDiagnostics)
}

// isImportDeclarationCode reports whether code names a diagnostic about an import's declaration. The
// resolution codes E_IMPORT_RESOLVE, E_IMPORT_CYCLE and E_PATH_ESCAPE are not among them.
func isImportDeclarationCode(code string) bool {
	switch code {
	case diag.E_IMPORT_NOT_ALLOWED.String(), diag.E_DUPLICATE_IMPORT.String(),
		diag.E_IMPORT_ALIAS_COLLISION.String(), diag.E_INVALID_ALIAS.String():
		return true
	default:
		return false
	}
}
