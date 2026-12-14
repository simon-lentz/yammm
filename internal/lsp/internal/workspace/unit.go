package workspace

import (
	"github.com/simon-lentz/yammm/internal/lsp/internal/protocol"

	"github.com/simon-lentz/yammm/internal/lsp/internal/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/internal/docstate"
	"github.com/simon-lentz/yammm/internal/lsp/internal/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/internal/markdown"
)

// Unit is one analysed text: a .yammm document, or one code block of a markdown document.
type Unit struct {
	Snapshot  *analysis.Snapshot // may be nil
	Doc       *docstate.Snapshot
	LocalLine int // the position in Doc's text
	LocalChar int
	Remap     *BlockRemap // nil for a .yammm document
}

// BlockRemap converts positions in a code block to the markdown document's.
type BlockRemap struct {
	mdSnap     *MarkdownDocumentSnapshot
	blockIndex int
}

func (r *BlockRemap) DocumentURI() string {
	return r.mdSnap.URI
}

func (r *BlockRemap) RemapRange(rng protocol.Range) protocol.Range {
	startLine, startChar := r.mdSnap.BlockPositionToMarkdown(r.blockIndex,
		int(rng.Start.Line), int(rng.Start.Character))
	endLine, endChar := r.mdSnap.BlockPositionToMarkdown(r.blockIndex,
		int(rng.End.Line), int(rng.End.Character))
	return protocol.Range{
		Start: protocol.Position{Line: lsputil.ToUInteger(startLine), Character: lsputil.ToUInteger(startChar)},
		End:   protocol.Position{Line: lsputil.ToUInteger(endLine), Character: lsputil.ToUInteger(endChar)},
	}
}

func (r *BlockRemap) RemapRangePtr(rng *protocol.Range) *protocol.Range {
	if rng == nil {
		return nil
	}
	remapped := r.RemapRange(*rng)
	return &remapped
}

// RemapDocumentSymbolRanges returns docSymbols with every range at any depth in the markdown document's
// positions. It copies the symbols, and returns nil when there are none.
func RemapDocumentSymbolRanges(docSymbols []protocol.DocumentSymbol, remap *BlockRemap) []protocol.DocumentSymbol {
	if len(docSymbols) == 0 {
		return nil
	}

	result := make([]protocol.DocumentSymbol, len(docSymbols))
	for i, sym := range docSymbols {
		result[i] = sym
		result[i].Range = remap.RemapRange(sym.Range)
		result[i].SelectionRange = remap.RemapRange(sym.SelectionRange)

		if len(sym.Children) > 0 {
			result[i].Children = RemapDocumentSymbolRanges(sym.Children, remap)
		}
	}

	return result
}

// ResolveUnit returns the unit at a cursor position, or nil when the document is not open or the cursor is in
// no code block. With snapshotRequired it also returns nil for a text not analysed yet, and otherwise the
// unit's Snapshot is nil.
func (w *Workspace) ResolveUnit(uri string, line, char int, snapshotRequired bool) *Unit {
	if mdSnap := w.GetMarkdownDocumentSnapshot(uri); mdSnap != nil {
		blockPos := mdSnap.MarkdownPositionToBlock(line, char)
		if blockPos == nil {
			return nil
		}

		if blockPos.BlockIndex >= len(mdSnap.Blocks) {
			return nil
		}

		var snapshot *analysis.Snapshot
		if blockPos.BlockIndex < len(mdSnap.Snapshots) {
			snapshot = mdSnap.Snapshots[blockPos.BlockIndex]
		}

		if snapshotRequired && snapshot == nil {
			return nil
		}

		blockDocSnap := BuildBlockDocumentSnapshot(mdSnap, mdSnap.Blocks[blockPos.BlockIndex])

		return &Unit{
			Snapshot:  snapshot,
			Doc:       blockDocSnap,
			LocalLine: blockPos.LocalLine,
			LocalChar: blockPos.LocalChar,
			Remap: &BlockRemap{
				mdSnap:     mdSnap,
				blockIndex: blockPos.BlockIndex,
			},
		}
	}

	snapshot := w.LatestSnapshot(uri)
	if snapshotRequired && snapshot == nil {
		return nil
	}

	doc := w.GetDocumentSnapshot(uri)
	if doc == nil {
		return nil
	}

	return &Unit{
		Snapshot:  snapshot,
		Doc:       doc,
		LocalLine: line,
		LocalChar: char,
		Remap:     nil,
	}
}

// ResolveAllUnits returns the document's analysed texts: the .yammm document, or each code block with a
// snapshot.
func (w *Workspace) ResolveAllUnits(uri string) []Unit {
	if mdSnap := w.GetMarkdownDocumentSnapshot(uri); mdSnap != nil {
		var units []Unit
		for i, snapshot := range mdSnap.Snapshots {
			if snapshot == nil || i >= len(mdSnap.Blocks) {
				continue
			}
			blockDocSnap := BuildBlockDocumentSnapshot(mdSnap, mdSnap.Blocks[i])
			units = append(units, Unit{
				Snapshot: snapshot,
				Doc:      blockDocSnap,
				Remap: &BlockRemap{
					mdSnap:     mdSnap,
					blockIndex: i,
				},
			})
		}
		return units
	}

	snapshot := w.LatestSnapshot(uri)
	if snapshot == nil {
		return nil
	}

	doc := w.GetDocumentSnapshot(uri)
	if doc == nil {
		return nil
	}

	return []Unit{{
		Snapshot: snapshot,
		Doc:      doc,
		Remap:    nil,
	}}
}

// BuildBlockDocumentSnapshot returns a code block as a document of its own, under the markdown document's URI
// and version.
func BuildBlockDocumentSnapshot(mdSnap *MarkdownDocumentSnapshot, block markdown.CodeBlock) *docstate.Snapshot {
	depths, inComment := docstate.ComputeBraceDepths(block.Content)
	return &docstate.Snapshot{
		URI:     mdSnap.URI,
		Version: mdSnap.Version,
		Text:    block.Content,
		LineState: &docstate.LineState{
			Version:        mdSnap.Version,
			BraceDepth:     depths,
			InBlockComment: inComment,
		},
	}
}
