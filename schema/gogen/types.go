package gogen

import (
	"strings"

	"github.com/simon-lentz/yammm/schema"
)

// goType returns the Go type of c, with one "[]" per List level. dataType is the Go name of the DataType that c
// names, and enum that of the inline enum it declares, each directly or as the innermost element.
func (g *generator) goType(c schema.Constraint, dataType, enum string) string {
	for depth := 0; ; depth++ {
		var elem string
		//exhaustive:enforce
		switch c.Kind() {
		case schema.ConstraintList:
			c = c.(schema.ListConstraint).Element() //nolint:errcheck // a load builds no other Constraint of this kind
			continue
		case schema.ConstraintAlias:
			elem = dataType
		case schema.ConstraintEnum:
			elem = enum
		case schema.ConstraintString, schema.ConstraintUUID, schema.ConstraintPattern:
			elem = "string"
		case schema.ConstraintInteger:
			elem = "int64"
		case schema.ConstraintFloat:
			elem = "float64"
		case schema.ConstraintBoolean:
			elem = "bool"
		case schema.ConstraintTimestamp:
			// The import is decided where time.Time is written, so no emitter can name it without importing it.
			g.needsTime = true
			elem = "time.Time"
		case schema.ConstraintDate:
			g.needsDate = true
			elem = dateGoName
		case schema.ConstraintVector:
			elem = "[]float64"
		}
		return strings.Repeat("[]", depth) + elem
	}
}

// isSliceKind reports whether a resolved kind renders as a Go slice, which an optional field keeps
// unpointered since nil already encodes absence.
func isSliceKind(k schema.ConstraintKind) bool {
	return k == schema.ConstraintList || k == schema.ConstraintVector
}
