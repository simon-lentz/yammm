// Package source places the bytes of a source: the position of an offset, and the offset of a line.
//
// A line ends at LF, CR LF, or a CR that no LF follows. A column counts runes from 1, and each byte that is not
// valid UTF-8 is one rune.
package source

import (
	"slices"
	"unicode/utf8"

	"github.com/simon-lentz/yammm/location"
)

// markStride is the bytes between two marks, before each moves back to a rune's start. A column counted from its
// line's start would make reading one long line quadratic.
const markStride = 64

// Text places the bytes of one source's content. It does not change, so it is safe for concurrent use.
type Text struct {
	content []byte
	// lines[i] is the byte offset of the start of line i+1.
	lines []int
	// marks[i] is the number of runes before mark(i).
	marks []int
}

// NewText indexes content, which the caller must not change after.
func NewText(content []byte) *Text {
	t := &Text{content: content, lines: lineStarts(content), marks: make([]int, len(content)/markStride+1)}
	for i := 1; i < len(t.marks); i++ {
		t.marks[i] = t.marks[i-1] + utf8.RuneCount(content[t.mark(i-1):t.mark(i)])
	}
	return t
}

func lineStarts(content []byte) []int {
	starts := []int{0}
	for i := 0; i < len(content); i++ {
		switch content[i] {
		case '\n':
			starts = append(starts, i+1)
		case '\r':
			if i+1 < len(content) && content[i+1] == '\n' {
				i++
			}
			starts = append(starts, i+1)
		}
	}
	return starts
}

// RuneStart returns the offset of the first byte of the rune that holds offset.
func (t *Text) RuneStart(offset int) int {
	if offset <= 0 || offset >= len(t.content) || utf8.RuneStart(t.content[offset]) {
		return offset
	}
	start := offset
	for start > max(0, offset-utf8.UTFMax+1) && !utf8.RuneStart(t.content[start]) {
		start--
	}
	if _, size := utf8.DecodeRune(t.content[start:]); start+size <= offset {
		return offset
	}
	return start
}

func (t *Text) mark(i int) int { return t.RuneStart(i * markStride) }

// runesBefore counts the runes before offset, a rune's start.
func (t *Text) runesBefore(offset int) int {
	i := offset / markStride
	return t.marks[i] + utf8.RuneCount(t.content[t.mark(i):offset])
}

// Position returns the position of offset, or the zero Position when it is outside [0, len(content)]. An offset
// inside a rune has that rune's column.
func (t *Text) Position(offset int) location.Position {
	if offset < 0 || offset > len(t.content) {
		return location.Position{}
	}
	line, starts := slices.BinarySearch(t.lines, offset)
	if !starts {
		line--
	}
	return location.Position{
		Line:   line + 1,
		Column: 1 + t.runesBefore(t.RuneStart(offset)) - t.runesBefore(t.lines[line]),
		Offset: offset,
	}
}

// LineStart returns the byte offset of a 1-based line's start, or false when there is no such line.
func (t *Text) LineStart(line int) (int, bool) {
	if line < 1 || line > len(t.lines) {
		return 0, false
	}
	return t.lines[line-1], true
}
