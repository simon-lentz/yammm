package testutil

import (
	"cmp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/simon-lentz/yammm/internal/lsp/internal/protocol"
)

// ApplyEdits applies edits, whose characters count UTF-16 code units, to text.
func ApplyEdits(text string, edits []protocol.TextEdit) string {
	if len(edits) == 0 {
		return text
	}

	// The last edit goes first, so the positions of the others still hold.
	sorted := make([]protocol.TextEdit, len(edits))
	copy(sorted, edits)
	slices.SortFunc(sorted, func(x, y protocol.TextEdit) int {
		a, b := x.Range, y.Range
		return cmp.Or(
			cmp.Compare(b.Start.Line, a.Start.Line),
			cmp.Compare(b.Start.Character, a.Start.Character),
		)
	})

	result := text
	for _, edit := range sorted {
		startOff := positionToByteOffset(result, int(edit.Range.Start.Line), int(edit.Range.Start.Character))
		endOff := positionToByteOffset(result, int(edit.Range.End.Line), int(edit.Range.End.Character))
		result = result[:startOff] + edit.NewText + result[endOff:]
	}
	return result
}

func positionToByteOffset(text string, line, char int) int {
	offset := 0

	for range line {
		idx := strings.IndexByte(text[offset:], '\n')
		if idx < 0 {
			return len(text)
		}
		offset += idx + 1
	}

	lineStart := offset

	utf16Units := 0
	pos := lineStart
	for pos < len(text) && text[pos] != '\n' {
		if utf16Units >= char {
			break
		}
		r, size := utf8.DecodeRuneInString(text[pos:])
		if r > 0xFFFF {
			utf16Units += 2
		} else {
			utf16Units++
		}
		pos += size
	}
	return pos
}
