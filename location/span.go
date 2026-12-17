package location

import (
	"cmp"
	"fmt"
)

// Span is the half-open range [Start, End) of a source. Nothing checks that Start is not after End. The zero
// value is no location.
type Span struct {
	Source SourceID

	Start Position

	// End is exclusive, and equals Start in a point span.
	End Position
}

func (s Span) IsZero() bool {
	return s == Span{}
}

// String returns "source:line:column" for a point span, "source:line:column-line:column" for any other, and
// "<no location>" for the zero Span. An unknown position is written "<unknown>".
func (s Span) String() string {
	if s.IsZero() {
		return "<no location>"
	}

	src := s.Source.String()
	if s.Start == s.End {
		return fmt.Sprintf("%s:%s", src, s.Start.String())
	}
	return fmt.Sprintf("%s:%s-%s", src, s.Start.String(), s.End.String())
}

// Contains reports whether p lies in the span, by byte offset, so a point span contains no position. A span
// or a position that is not valid contains, and is contained by, nothing.
func (s Span) Contains(p Position) bool {
	if !s.Start.IsValid() || !s.End.IsValid() || !p.IsValid() {
		return false
	}
	return p.Offset >= s.Start.Offset && p.Offset < s.End.Offset
}

// Compare orders spans by source text, then start, then end, each by line and column, then by the byte
// offsets. It returns -1, 0 or +1, and 0 only when s == t.
func (s Span) Compare(t Span) int {
	return cmp.Or(
		cmp.Compare(s.Source.String(), t.Source.String()),
		comparePositions(s.Start, t.Start),
		comparePositions(s.End, t.End),
		cmp.Compare(s.Start.Offset, t.Start.Offset),
		cmp.Compare(s.End.Offset, t.End.Offset),
	)
}

func comparePositions(a, b Position) int {
	if c := cmp.Compare(a.Line, b.Line); c != 0 {
		return c
	}
	return cmp.Compare(a.Column, b.Column)
}
