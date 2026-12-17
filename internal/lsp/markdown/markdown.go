// Package markdown extracts the yammm code blocks of Markdown documents.
package markdown

import (
	"fmt"
	"strings"

	"github.com/simon-lentz/yammm/internal/gfm"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/location"
)

// CodeBlock is a yammm fenced code block of a Markdown document. [ExtractCodeBlocks] leaves SourceID,
// SourceKey and PrefixLines zero.
type CodeBlock struct {
	Content     string // the content lines, joined by newlines
	SourceID    location.SourceID
	SourceKey   string // the key under SyntheticRoot that mints SourceID
	StartLine   int    // 0-based line after the opening fence
	EndLine     int    // 0-based line of the closing fence, or the line after the block
	PrefixLines int    // synthetic lines prepended to Content for analysis
	// Columns holds where each content line starts in the document.
	Columns []Column
}

// Column is where a content line's text starts in its document line, and the spaces of a split tab before it.
// Only container markers and blanks, all ASCII, come before Start, so it counts bytes and UTF-16 units alike.
type Column struct {
	Start, Pad int
}

// ExtractCodeBlocks returns the fenced code blocks of content whose language is yammm, in any case, as GitHub
// reads them, without blank ones.
func ExtractCodeBlocks(content string) []CodeBlock {
	var blocks []CodeBlock
	for _, b := range gfm.Parse([]byte(content)).FencedBlocks() {
		if !strings.EqualFold(b.Language(), "yammm") {
			continue
		}
		texts := make([]string, len(b.Lines))
		columns := make([]Column, len(b.Lines))
		for i, l := range b.Lines {
			texts[i] = l.Text
			columns[i] = Column{Start: l.Column, Pad: l.Pad}
		}
		joined := strings.Join(texts, "\n")
		if strings.TrimSpace(joined) == "" {
			continue
		}
		blocks = append(blocks, CodeBlock{
			Content:   joined,
			StartLine: b.Open + 1,
			EndLine:   b.Close,
			Columns:   columns,
		})
	}
	return blocks
}

// ToBlock returns the block-local column of a document column on content line i. It reports false for a column
// before the line's text, a split tab's excepted.
func (b CodeBlock) ToBlock(i, char int) (int, bool) {
	if i < 0 || i >= len(b.Columns) {
		return char, true
	}
	c := b.Columns[i]
	switch {
	case char >= c.Start:
		return c.Pad + char - c.Start, true
	case c.Pad > 0 && char == c.Start-1:
		return 0, true
	}
	return 0, false
}

// ToDocument is the inverse of [CodeBlock.ToBlock]. A column in a split tab's spaces is the tab's.
func (b CodeBlock) ToDocument(i, char int) int {
	if i < 0 || i >= len(b.Columns) {
		return char
	}
	c := b.Columns[i]
	if char < c.Pad {
		return c.Start - 1
	}
	return c.Start + char - c.Pad
}

// NeedsSchemaPrefix reports whether content declares no schema, so its analysis needs one prepended.
func NeedsSchemaPrefix(content string) bool {
	return parse.FirstToken(content) != "schema"
}

// SyntheticRoot is the root every markdown block is loaded under. A block is no file, so its identity is
// synthetic.
const SyntheticRoot = "markdown://block"

// VirtualSourceID returns the identity of the code block at the 0-based blockIndex, and the key that mints it
// under [SyntheticRoot]. The index alone decides both, since each block is analysed alone.
func VirtualSourceID(blockIndex int) (id location.SourceID, key string) {
	key = fmt.Sprintf("block-%d.yammm", blockIndex)
	id, err := location.NewSourceID(SyntheticRoot + "/" + key)
	if err != nil {
		panic(fmt.Sprintf("virtual source ID for block %d: %v", blockIndex, err)) // cannot happen: the root and the key are fixed forms
	}
	return id, key
}
