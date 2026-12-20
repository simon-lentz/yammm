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
		case schema.KindList:
			c = c.(schema.ListConstraint).Element() //nolint:errcheck // a load builds no other Constraint of this kind
			continue
		case schema.KindAlias:
			elem = dataType
		case schema.KindEnum:
			elem = enum
		case schema.KindString, schema.KindUUID, schema.KindPattern:
			elem = "string"
		case schema.KindInteger:
			elem = "int64"
		case schema.KindFloat:
			elem = "float64"
		case schema.KindBoolean:
			elem = "bool"
		case schema.KindTimestamp:
			// The import is decided where time.Time is written, so no emitter can name it without importing it.
			g.needsTime = true
			elem = "time.Time"
		case schema.KindDate:
			g.needsDate = true
			elem = dateGoName
		case schema.KindVector:
			elem = "[]float64"
		}
		return strings.Repeat("[]", depth) + elem
	}
}

// isSliceKind reports whether a resolved kind renders as a Go slice, which an optional field keeps
// unpointered since nil already encodes absence.
func isSliceKind(k schema.ConstraintKind) bool {
	return k == schema.KindList || k == schema.KindVector
}
