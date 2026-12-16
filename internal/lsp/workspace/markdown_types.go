package workspace

import (
	"github.com/simon-lentz/yammm/internal/lsp/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/markdown"
)

// markdownDocument is the state of an open markdown file, guarded by Workspace.mu. Blocks and Snapshots are
// the analysis of the text at AnalyzedVersion, and are only replaced together.
type markdownDocument struct {
	URI             string
	Version         int
	Text            string
	Blocks          []markdown.CodeBlock
	Snapshots       []*analysis.Snapshot
	AnalyzedVersion int
	analyzed        bool
}

// snapshot returns a copy of the document's analysed state.
func (md *markdownDocument) snapshot() *MarkdownDocumentSnapshot {
	snap := &MarkdownDocumentSnapshot{
		URI:       md.URI,
		Version:   md.AnalyzedVersion,
		Blocks:    make([]markdown.CodeBlock, len(md.Blocks)),
		Snapshots: make([]*analysis.Snapshot, len(md.Snapshots)),
	}
	copy(snap.Blocks, md.Blocks)
	copy(snap.Snapshots, md.Snapshots)
	return snap
}

// MarkdownDocumentSnapshot is an immutable view of an analysed markdown document.
type MarkdownDocumentSnapshot struct {
	URI       string
	Version   int
	Blocks    []markdown.CodeBlock
	Snapshots []*analysis.Snapshot
}

// BlockPosition is a position inside one code block.
type BlockPosition struct {
	BlockIndex int
	LocalLine  int
	LocalChar  int
}

// MarkdownPositionToBlock converts a markdown position to the analysed text of the block that holds it, or
// returns nil when no block's text does.
func (snap *MarkdownDocumentSnapshot) MarkdownPositionToBlock(line, char int) *BlockPosition {
	for i, block := range snap.Blocks {
		if line < block.StartLine || line >= block.EndLine {
			continue
		}
		local, ok := block.ToBlock(line-block.StartLine, char)
		if !ok {
			return nil
		}
		return &BlockPosition{
			BlockIndex: i,
			LocalLine:  line - block.StartLine + block.PrefixLines,
			LocalChar:  local,
		}
	}
	return nil
}

// BlockPositionToMarkdown is the inverse of [MarkdownDocumentSnapshot.MarkdownPositionToBlock]. A position in
// the synthetic prefix is the block's start, and (-1, -1) is returned for a block that does not exist.
func (snap *MarkdownDocumentSnapshot) BlockPositionToMarkdown(blockIndex, localLine, localChar int) (int, int) {
	if blockIndex < 0 || blockIndex >= len(snap.Blocks) {
		return -1, -1
	}
	block := snap.Blocks[blockIndex]
	i := localLine - block.PrefixLines
	if i < 0 {
		i, localChar = 0, 0
	}
	return block.StartLine + i, block.ToDocument(i, localChar)
}
