package lsputil

import (
	"strings"
	"unicode/utf8"

	"github.com/simon-lentz/yammm/location"

	"github.com/simon-lentz/yammm/internal/lsp/protocol"
)

// ToUInteger converts n, with a negative value as 0.
func ToUInteger(n int) protocol.UInteger {
	if n < 0 {
		return 0
	}
	return protocol.UInteger(n) //nolint:gosec // clamped to non-negative
}

// ByteOffsetFromLSP converts a 0-based LSP line and character to a byte offset. The character counts UTF-16
// code units in the text the client holds, which [Texts] defines, and one in the middle of a surrogate pair
// gives the rune's start. It returns false when the source or the line is unknown.
func ByteOffsetFromLSP(sources *Texts, id location.SourceID, line, char int) (int, bool) {
	if sources == nil {
		return 0, false
	}

	// An LSP line is 0-based, and a registry line is 1-based.
	lineStart, ok := sources.characterOrigin(id, line+1)
	if !ok {
		return 0, false
	}

	content, ok := sources.ContentBySource(id)
	if !ok {
		return 0, false
	}

	return UTF16CharToByteOffset(content, lineStart, char), true
}

// UTF16CharToByteOffset returns the byte offset that is charOffset UTF-16 code units after lineStart,
// stopping at the line's end. Invalid UTF-8 counts one unit for each maximal subpart, as a decoder writes one
// U+FFFD for it, and an offset inside a surrogate pair gives the rune's start.
func UTF16CharToByteOffset(content []byte, lineStart, charOffset int) int {
	if charOffset <= 0 {
		return lineStart
	}

	pos := lineStart
	utf16Units := 0

	for pos < len(content) && utf16Units < charOffset {
		r, size := decodeRune(content[pos:])
		if r == '\n' {
			break
		}

		if r > 0xFFFF {
			if utf16Units+2 > charOffset && utf16Units+1 == charOffset {
				return pos
			}
			utf16Units += 2
		} else {
			utf16Units++
		}
		pos += size
	}

	return pos
}

// PositionFromLSP converts an LSP position to a location.Position. It returns false when the source or the
// line is unknown.
func PositionFromLSP(
	sources *Texts,
	sourceID location.SourceID,
	lspLine, lspChar int,
) (location.Position, bool) {
	byteOffset, ok := ByteOffsetFromLSP(sources, sourceID, lspLine, lspChar)
	if !ok {
		return location.Position{}, false
	}

	return sources.PositionAt(sourceID, byteOffset), true
}

// ByteToUTF16Offset returns the number of UTF-16 code units from lineStart to targetByte, both byte offsets
// in content. It is the inverse of [UTF16CharToByteOffset].
func ByteToUTF16Offset(content []byte, lineStart, targetByte int) int {
	if targetByte <= lineStart {
		return 0
	}

	utf16Units := 0
	pos := lineStart

	for pos < targetByte && pos < len(content) {
		r, size := decodeRune(content[pos:])
		if r == '\n' {
			break
		}

		if pos+size > targetByte {
			break
		}

		if r > 0xFFFF {
			utf16Units += 2
		} else {
			utf16Units++
		}
		pos += size
	}

	return utf16Units
}

// SpanToLSPRange converts span to 0-based line and character pairs, the characters in UTF-16 units of the
// text the client holds, which [Texts] defines. A source or line sources does not hold gives the rune column
// less one, and an unknown end takes the start's position. It returns false for a nil sources, a zero span
// and an unknown start.
func SpanToLSPRange(sources *Texts, span location.Span) (start, end [2]int, ok bool) {
	if span.IsZero() || !span.Start.IsValid() {
		return [2]int{}, [2]int{}, false
	}

	if sources == nil {
		return [2]int{}, [2]int{}, false
	}

	content, hasContent := sources.ContentBySource(span.Source)

	startLine := max(span.Start.Line-1, 0)
	var startChar int
	if hasContent {
		lineStartByte, lineOk := sources.characterOrigin(span.Source, span.Start.Line)
		if lineOk {
			startChar = ByteToUTF16Offset(content, lineStartByte, span.Start.Offset)
		} else {
			startChar = span.Start.Column - 1
		}
	} else {
		startChar = span.Start.Column - 1
	}

	endLine := startLine
	endChar := startChar
	if span.End.IsValid() {
		endLine = max(span.End.Line-1, 0)
		if hasContent {
			lineStartByte, lineOk := sources.characterOrigin(span.Source, span.End.Line)
			if lineOk {
				endChar = ByteToUTF16Offset(content, lineStartByte, span.End.Offset)
			} else {
				endChar = span.End.Column - 1
			}
		} else {
			endChar = span.End.Column - 1
		}
	}

	return [2]int{startLine, startChar}, [2]int{endLine, endChar}, true
}

// SpanToProtocolRange is [SpanToLSPRange] as a protocol.Range. Where that gives no range, the result is the
// span's own lines and columns, each less one and at least zero.
func SpanToProtocolRange(sources *Texts, span location.Span) protocol.Range {
	start, end, ok := SpanToLSPRange(sources, span)
	if ok {
		return protocol.Range{
			Start: protocol.Position{
				Line:      ToUInteger(start[0]),
				Character: ToUInteger(start[1]),
			},
			End: protocol.Position{
				Line:      ToUInteger(end[0]),
				Character: ToUInteger(end[1]),
			},
		}
	}
	return protocol.Range{
		Start: protocol.Position{
			Line:      ToUInteger(max(span.Start.Line-1, 0)),
			Character: ToUInteger(max(span.Start.Column-1, 0)),
		},
		End: protocol.Position{
			Line:      ToUInteger(max(span.End.Line-1, 0)),
			Character: ToUInteger(max(span.End.Column-1, 0)),
		},
	}
}

// decodeRune is [utf8.DecodeRune], except that invalid UTF-8 is one [utf8.RuneError] for each maximal subpart
// (Unicode 15, section 3.9, Table 3-7), as the WHATWG decoder an editor reads a file with counts it.
func decodeRune(b []byte) (rune, int) {
	r, size := utf8.DecodeRune(b)
	if r != utf8.RuneError || size > 1 || len(b) == 0 {
		return r, size
	}
	lo, hi := byte(0x80), byte(0xBF)
	var need int
	switch c := b[0]; {
	case c >= 0xC2 && c <= 0xDF:
		need = 1
	case c == 0xE0:
		need, lo = 2, 0xA0
	case c == 0xED:
		need, hi = 2, 0x9F
	case c >= 0xE1 && c <= 0xEF:
		need = 2
	case c == 0xF0:
		need, lo = 3, 0x90
	case c == 0xF4:
		need, hi = 3, 0x8F
	case c >= 0xF1 && c <= 0xF3:
		need = 3
	default:
		return utf8.RuneError, 1
	}
	n := 1
	for ; n <= need && n < len(b); n++ {
		if b[n] < lo || b[n] > hi {
			break
		}
		lo, hi = 0x80, 0xBF
	}
	return utf8.RuneError, n
}

// LineBounds returns the byte offsets of the start and end of a 0-based line of text, and false for a line
// past its end.
func LineBounds(text string, line int) (start, end int, ok bool) {
	for range line {
		next := strings.IndexByte(text[start:], '\n')
		if next < 0 {
			return 0, 0, false
		}
		start += next + 1
	}
	end = len(text)
	if next := strings.IndexByte(text[start:], '\n'); next >= 0 {
		end = start + next
	}
	return start, end, true
}
