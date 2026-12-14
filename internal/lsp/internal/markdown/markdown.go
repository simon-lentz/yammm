// Package markdown extracts yammm code blocks from markdown documents.
package markdown

import (
	"fmt"
	"strings"

	"github.com/simon-lentz/yammm/location"
)

// CodeBlock is a yammm fenced code block of a markdown document. [ExtractCodeBlocks] leaves SourceID,
// SourceKey and PrefixLines zero.
type CodeBlock struct {
	Content     string // without fences
	SourceID    location.SourceID
	SourceKey   string // the key under SyntheticRoot that mints SourceID
	StartLine   int    // 0-based line after the opening fence
	EndLine     int    // 0-based line of the closing fence
	FenceChar   byte   // '`' or '~'
	PrefixLines int    // synthetic lines prepended to Content for analysis
}

type markdownState int

const (
	stateNormal markdownState = iota
	stateInBlock
)

// ExtractCodeBlocks returns the yammm fenced code blocks of content in document order, without blank and
// unclosed ones. content must have LF line endings. A fence that opens a block has no indent.
func ExtractCodeBlocks(content string) []CodeBlock {
	lines := strings.Split(content, "\n")
	state := stateNormal

	var blocks []CodeBlock
	var fenceChar byte
	var fenceLen int
	var blockStartLine int
	var contentLines []string

	for lineNum, line := range lines {
		switch state {
		case stateNormal:
			trimmed := strings.TrimLeft(line, " ")
			indent := len(line) - len(trimmed)

			// Four spaces make an indented code block.
			if indent > 3 {
				continue
			}

			// A fence indented 1 to 3 spaces opens no block here.
			if indent >= 1 {
				continue
			}

			ch, count := scanFenceChars(line)
			if count < 3 {
				continue
			}

			infoString := strings.TrimSpace(line[count:])
			if !strings.EqualFold(infoString, "yammm") {
				continue
			}

			fenceChar = ch
			fenceLen = count
			blockStartLine = lineNum + 1
			contentLines = nil
			state = stateInBlock

		case stateInBlock:
			stripped, closingIndent := stripUpTo3Spaces(line)

			if closingIndent <= 3 && len(stripped) > 0 && stripped[0] == fenceChar {
				count := countLeadingChar(stripped, fenceChar)
				if count >= fenceLen && isBlankOrEmpty(stripped[count:]) {
					joined := strings.Join(contentLines, "\n")
					if strings.TrimSpace(joined) != "" {
						blocks = append(blocks, CodeBlock{
							Content:   joined,
							StartLine: blockStartLine,
							EndLine:   lineNum,
							FenceChar: fenceChar,
						})
					}
					state = stateNormal
					continue
				}
			}

			contentLines = append(contentLines, line)
		}
	}

	return blocks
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

// HasSchemaDeclaration reports whether a line of content starts with the schema keyword. It reads no
// comments, so a declaration inside a block comment counts.
func HasSchemaDeclaration(content string) bool {
	for line := range strings.SplitSeq(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "schema ") || strings.HasPrefix(trimmed, "schema\t") {
			return true
		}
	}
	return false
}

// scanFenceChars returns the fence character that starts the line and the length of its run, or (0, 0).
func scanFenceChars(line string) (byte, int) {
	if len(line) == 0 {
		return 0, 0
	}
	ch := line[0]
	if ch != '`' && ch != '~' {
		return 0, 0
	}
	count := 0
	for count < len(line) && line[count] == ch {
		count++
	}
	return ch, count
}

func stripUpTo3Spaces(line string) (string, int) {
	indent := 0
	for indent < 3 && indent < len(line) && line[indent] == ' ' {
		indent++
	}
	return line[indent:], indent
}

func countLeadingChar(s string, ch byte) int {
	count := 0
	for count < len(s) && s[count] == ch {
		count++
	}
	return count
}

func isBlankOrEmpty(s string) bool {
	return strings.TrimSpace(s) == ""
}
