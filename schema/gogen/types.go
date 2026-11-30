package gogen

import (
	"errors"
	"fmt"
	"strings"

	"github.com/simon-lentz/yammm/schema"
)

// goBaseType maps a resolved constraint to its Go type, a Date to the generated
// Date type. A List nested n deep is n "[]" prefixes before its innermost
// element's type, built once, so the cost is linear in n.
func (g *generator) goBaseType(c schema.Constraint) (string, error) {
	depth := 0
	for {
		lc, ok := schema.ResolveAlias(c).(schema.ListConstraint)
		if !ok {
			break
		}
		depth++
		c = lc.Element()
	}
	elem, err := g.goElemType(c)
	if err != nil {
		return "", err
	}
	return strings.Repeat("[]", depth) + elem, nil
}

// goElemType is [generator.goBaseType] for a constraint that does not resolve
// to a List.
func (g *generator) goElemType(c schema.Constraint) (string, error) {
	c = schema.ResolveAlias(c)
	//exhaustive:enforce
	switch c.Kind() {
	case schema.KindString, schema.KindUUID, schema.KindPattern, schema.KindEnum:
		return "string", nil
	case schema.KindInteger:
		return "int64", nil
	case schema.KindFloat:
		return "float64", nil
	case schema.KindBoolean:
		return "bool", nil
	case schema.KindTimestamp:
		// The import is decided where time.Time is written, so no
		// emitter can name it without importing it.
		g.needsTime = true
		return "time.Time", nil
	case schema.KindDate:
		// The Date type is declared where its name is written, as the import is.
		g.needsDate = true
		return dateGoName, nil
	case schema.KindVector:
		return "[]float64", nil
	case schema.KindList:
		// goBaseType strips every ListConstraint, so a List kind here is held
		// by some other type.
		return "", errors.New("gogen: List kind without ListConstraint")
	case schema.KindAlias:
		// Reachable only for an unresolved or cyclic alias, which ResolveAlias
		// returns unchanged; a completed schema never gets here.
		return "", errors.New("gogen: unresolved alias constraint")
	default:
		return "", fmt.Errorf("gogen: unhandled constraint kind %v", c.Kind())
	}
}

// isSliceKind reports whether a resolved kind renders as a Go slice, which an
// optional field keeps unpointered since nil already encodes absence.
func isSliceKind(k schema.ConstraintKind) bool {
	return k == schema.KindList || k == schema.KindVector
}
