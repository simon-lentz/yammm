// Package markdown extracts yammm code blocks from markdown documents.
package markdown

import (
	"fmt"
	"strings"

	"github.com/simon-lentz/yammm/location"
)

// CodeBlock represents a yammm fenced code block extracted from a markdown document.
// SourceID and SourceKey are zero after extraction; workspace integration
// populates them via VirtualSourceID.
type CodeBlock struct {
	Content     string            // Block content (without fences), lines joined by "\n"
	SourceID    location.SourceID // Virtual SourceID — zero-value from ExtractCodeBlocks
	SourceKey   string            // The key under SyntheticRoot that mints SourceID
	StartLine   int               // 0-based line where content starts (line after opening fence)
	EndLine     int               // 0-based line of closing fence
	FenceChar   byte              // '`' or '~'
	PrefixLines int               // Synthetic lines prepended to Content for analysis (0 = none)
}

// markdownState represents the current state of the markdown parser.
type markdownState int

const (
	stateNormal markdownState = iota
	stateInBlock
)

// ExtractCodeBlocks extracts yammm fenced code blocks from markdown content.
// Content should have normalized line endings (LF only), matching the workspace
// normalization contract (NormalizeLineEndings in internal/docstate/normalize.go).
// Returns blocks in document order with accurate line positions.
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
			// Measure leading spaces.
			trimmed := strings.TrimLeft(line, " ")
			indent := len(line) - len(trimmed)

			// 4+ spaces is indented code block territory, not a fence.
			if indent > 3 {
				continue
			}

			// Fences indented 1-3 spaces are deliberately not treated
			// as fence toggles: only zero-indent fences delimit code
			// blocks in this scanner.
			if indent >= 1 {
				continue
			}

			// Only zero-indent reaches here — scan for 3+ consecutive '`' or '~'.
			ch, count := scanFenceChars(line)
			if count < 3 {
				continue
			}

			// Parse info string (everything after fence chars).
			infoString := strings.TrimSpace(line[count:])
			if !strings.EqualFold(infoString, "yammm") {
				continue
			}

			// Enter IN_BLOCK state.
			fenceChar = ch
			fenceLen = count
			blockStartLine = lineNum + 1
			contentLines = nil
			state = stateInBlock

		case stateInBlock:
			// Strip up to 3 leading spaces for closing fence check.
			stripped, closingIndent := stripUpTo3Spaces(line)

			// Check for closing fence.
			if closingIndent <= 3 && len(stripped) > 0 && stripped[0] == fenceChar {
				count := countLeadingChar(stripped, fenceChar)
				if count >= fenceLen && isBlankOrEmpty(stripped[count:]) {
					// Valid closing fence — emit block if non-empty.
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

			// Not a closing fence — accumulate content line.
			contentLines = append(contentLines, line)
		}
	}

	return blocks
}

// SyntheticRoot is the root every markdown block is loaded under. A block is
// text inside a document and no file, so its identity is synthetic and no site
// asks the filesystem about it.
const SyntheticRoot = "markdown://block"

// VirtualSourceID returns the identity of the code block at the 0-based
// blockIndex, and the key that mints it under [SyntheticRoot]. Each block is
// analysed alone, so the index tells the blocks of one analysis apart.
func VirtualSourceID(blockIndex int) (id location.SourceID, key string) {
	key = fmt.Sprintf("block-%d.yammm", blockIndex)
	id, err := location.NewSourceID(SyntheticRoot + "/" + key)
	if err != nil {
		panic(fmt.Sprintf("virtual source ID for block %d: %v", blockIndex, err)) // the root and the key are fixed forms the identity rule takes
	}
	return id, key
}

// HasSchemaDeclaration reports whether content contains a schema declaration line.
// Conservative: scans line-by-line after trimming whitespace, without attempting
// to parse comments or string literals. A schema declaration inside a block comment
// produces a false positive (safe: prefix synthesis is suppressed for an already-valid
// block). A commented-out declaration like "// schema ..." does NOT match because the
// trimmed line starts with "//", not "schema".
//
// COUPLING: assumes every valid yammm schema requires a top-level "schema" declaration.
// If the yammm grammar ever makes this optional, this function and the snippetPrefix
// logic in AnalyzeMarkdownAndPublish (internal/workspace/markdown.go) must be updated together.
func HasSchemaDeclaration(content string) bool {
	for line := range strings.SplitSeq(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "schema ") || strings.HasPrefix(trimmed, "schema\t") {
			return true
		}
	}
	return false
}

// scanFenceChars returns the fence character and count of consecutive fence
// characters from the start of the line. Returns (0, 0) if the line doesn't
// start with '`' or '~'.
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

// stripUpTo3Spaces strips 0-3 leading spaces from a line.
// Returns the stripped line and the number of spaces removed.
func stripUpTo3Spaces(line string) (string, int) {
	indent := 0
	for indent < 3 && indent < len(line) && line[indent] == ' ' {
		indent++
	}
	return line[indent:], indent
}

// countLeadingChar counts consecutive occurrences of ch from the start of s.
func countLeadingChar(s string, ch byte) int {
	count := 0
	for count < len(s) && s[count] == ch {
		count++
	}
	return count
}

// isBlankOrEmpty reports whether s is empty or contains only whitespace.
func isBlankOrEmpty(s string) bool {
	return strings.TrimSpace(s) == ""
}
