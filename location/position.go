package location

import "fmt"

// Position identifies a point in a UTF-8 encoded source file, as [go/token.Position] does. The zero value is
// an unknown position. Every producer in this module sets all three fields, so an Offset of 0 in a valid
// position is the first byte.
type Position struct {
	// Line is the 1-based line number, or zero for an unknown position.
	Line int

	// Column is the 1-based column number, counted in Unicode code points.
	Column int

	// Offset is the 0-based byte offset.
	Offset int
}

// IsValid reports whether Line is above zero.
func (p Position) IsValid() bool {
	return p.Line > 0
}

func (p Position) String() string {
	if !p.IsValid() {
		return "<unknown>"
	}
	return fmt.Sprintf("%d:%d", p.Line, p.Column)
}
