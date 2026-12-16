package workspace

import (
	"context"

	"github.com/simon-lentz/yammm/internal/lsp/protocol"

	"github.com/simon-lentz/yammm/internal/lsp/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/docstate"
	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/markdown"
)

// Unit is one analysed text: a .yammm document, or one code block of a markdown document.
type Unit struct {
	Snapshot  *analysis.Snapshot // nil for a block no analysis has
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
// positions. A symbol the block's synthetic prefix declares is replaced by its children, since the reader
// never wrote it. It copies the symbols, and returns nil when there are none.
func RemapDocumentSymbolRanges(docSymbols []protocol.DocumentSymbol, remap *BlockRemap) []protocol.DocumentSymbol {
	var result []protocol.DocumentSymbol
	prefix := remap.mdSnap.Blocks[remap.blockIndex].PrefixLines
	for _, sym := range docSymbols {
		if int(sym.SelectionRange.Start.Line) < prefix {
			result = append(result, RemapDocumentSymbolRanges(sym.Children, remap)...)
			continue
		}
		sym.Range = remap.RemapRange(sym.Range)
		sym.SelectionRange = remap.RemapRange(sym.SelectionRange)
		sym.Children = RemapDocumentSymbolRanges(sym.Children, remap)
		result = append(result, sym)
	}
	return result
}

// ResolveUnit returns the unit at a cursor position once the analysis of the document's current text is
// accepted, or nil when the document is not open, the cursor is in no code block or ctx ends.
func (w *Workspace) ResolveUnit(ctx context.Context, uri string, line, char int) *Unit {
	if w.isMarkdown(uri) {
		mdSnap := w.waitForMarkdown(ctx, uri)
		if mdSnap == nil {
			return nil
		}
		blockPos := mdSnap.MarkdownPositionToBlock(line, char)
		if blockPos == nil || blockPos.BlockIndex >= len(mdSnap.Snapshots) {
			return nil
		}
		return &Unit{
			Snapshot:  mdSnap.Snapshots[blockPos.BlockIndex],
			Doc:       BuildBlockDocumentSnapshot(mdSnap, mdSnap.Blocks[blockPos.BlockIndex]),
			LocalLine: blockPos.LocalLine,
			LocalChar: blockPos.LocalChar,
			Remap:     &BlockRemap{mdSnap: mdSnap, blockIndex: blockPos.BlockIndex},
		}
	}

	snapshot, doc := w.Current(ctx, uri)
	if doc == nil {
		return nil
	}
	return &Unit{Snapshot: snapshot, Doc: doc, LocalLine: line, LocalChar: char}
}

// ResolveAllUnits returns the document's analysed texts, the .yammm document or each code block, once the
// analysis of its current text is accepted.
func (w *Workspace) ResolveAllUnits(ctx context.Context, uri string) []Unit {
	if w.isMarkdown(uri) {
		mdSnap := w.waitForMarkdown(ctx, uri)
		if mdSnap == nil {
			return nil
		}
		var units []Unit
		for i, snapshot := range mdSnap.Snapshots {
			if snapshot == nil || i >= len(mdSnap.Blocks) {
				continue
			}
			units = append(units, Unit{
				Snapshot: snapshot,
				Doc:      BuildBlockDocumentSnapshot(mdSnap, mdSnap.Blocks[i]),
				Remap:    &BlockRemap{mdSnap: mdSnap, blockIndex: i},
			})
		}
		return units
	}

	snapshot, doc := w.Current(ctx, uri)
	if doc == nil {
		return nil
	}
	return []Unit{{Snapshot: snapshot, Doc: doc}}
}

// BuildBlockDocumentSnapshot returns a code block as a document of its own, under the markdown document's URI
// and version.
func BuildBlockDocumentSnapshot(mdSnap *MarkdownDocumentSnapshot, block markdown.CodeBlock) *docstate.Snapshot {
	return &docstate.Snapshot{URI: mdSnap.URI, Version: mdSnap.Version, Text: block.Content}
}
