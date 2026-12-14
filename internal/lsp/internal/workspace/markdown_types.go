package workspace

import (
	"github.com/simon-lentz/yammm/internal/lsp/internal/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/internal/markdown"
)

// markdownDocument is the state of an open markdown file, guarded by Workspace.mu. Blocks and Snapshots are
// only replaced together.
type markdownDocument struct {
	URI       string
	Version   int
	Text      string
	Blocks    []markdown.CodeBlock
	Snapshots []*analysis.Snapshot
}

// MarkdownDocumentSnapshot is an immutable view of an open markdown document.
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
// returns nil when no block does. The character passes through unchanged.
func (snap *MarkdownDocumentSnapshot) MarkdownPositionToBlock(line, char int) *BlockPosition {
	for i, block := range snap.Blocks {
		contentEndLine := block.EndLine - 1
		if line >= block.StartLine && line <= contentEndLine {
			return &BlockPosition{
				BlockIndex: i,
				LocalLine:  line - block.StartLine + block.PrefixLines,
				LocalChar:  char,
			}
		}
	}
	return nil
}

// BlockPositionToMarkdown is the inverse of [MarkdownDocumentSnapshot.MarkdownPositionToBlock]. It returns
// (-1, -1) for a block that does not exist.
func (snap *MarkdownDocumentSnapshot) BlockPositionToMarkdown(blockIndex, localLine, localChar int) (int, int) {
	if blockIndex < 0 || blockIndex >= len(snap.Blocks) {
		return -1, -1
	}
	return snap.Blocks[blockIndex].StartLine + localLine - snap.Blocks[blockIndex].PrefixLines, localChar
}
