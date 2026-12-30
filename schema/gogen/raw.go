package gogen

import (
	"fmt"

	"github.com/simon-lentz/yammm/schema"
)

const (
	// rawPropertiesMethod is the method of a concrete type's struct.
	rawPropertiesMethod = "RawProperties"
	// rawMethod does the same for the values that only another value's map holds: a part type's struct, an EDGE_
	// struct and a List DataType. No field has an unexported name.
	rawMethod = "raw"
)

const rawListHelper = `// rawList returns raw of each element of list, and nil for a nil list.
func rawList[T, R any](list []T, raw func(T) R) []any {
	if list == nil {
		return nil
	}
	out := make([]any, len(list))
	for i, e := range list {
		out[i] = raw(e)
	}
	return out
}

`

// rawEntry is one key of a struct's map. An optional entry has no key when its field is nil.
type rawEntry struct {
	wire, field, expr string
	optional          bool
}

// emitRawMethod writes the method of goName's struct that returns its fields as a property map.
func (g *generator) emitRawMethod(goName, method string, entries []rawEntry) {
	if method == rawPropertiesMethod {
		fmt.Fprintf(g.buf, "// %s returns v as the property map that instance validation reads. A nil\n// field has no key in it.\n", method)
	}
	fmt.Fprintf(g.buf, "func (v *%s) %s() map[string]any {\nif v == nil {\nreturn nil\n}\nm := map[string]any{\n", goName, method)
	for _, e := range entries {
		if !e.optional {
			fmt.Fprintf(g.buf, "%q: %s,\n", e.wire, e.expr)
		}
	}
	g.buf.WriteString("}\n")
	for _, e := range entries {
		if e.optional {
			fmt.Fprintf(g.buf, "if v.%s != nil {\nm[%q] = %s\n}\n", e.field, e.wire, e.expr)
		}
	}
	g.buf.WriteString("return m\n}\n\n")
}

// rawProperty returns the entry of p, which the struct holds under wire.
func (g *generator) rawProperty(p schema.Property, wire string, fields map[string]string) rawEntry {
	e := rawEntry{wire: wire, field: fields[wire], optional: p.IsOptional() || isSliceProperty(p)}
	e.expr = "v." + e.field
	switch {
	case holdsTimeStruct(p.Constraint()):
		e.expr = g.rawExpr(p.Constraint(), g.dtFields[p.Origin()], e.expr)
	case isPointerField(p):
		e.expr = "*" + e.expr
	}
	return e
}

func (g *generator) rawRelation(rel schema.Relation, fields map[string]string) rawEntry {
	e := rawEntry{wire: rel.FieldName(), field: fields[rel.FieldName()], optional: true}
	e.expr = "v." + e.field
	switch {
	case rel.Kind() == schema.RelationComposition:
		e.expr = g.rawListExpr("", e.expr, "(*"+g.names.types[rel.TargetID()]+")."+rawMethod)
	case rel.IsMany():
		e.expr = g.rawListExpr("", e.expr, "(*"+g.names.edges[rel]+")."+rawMethod)
	default:
		e.expr += "." + rawMethod + "()"
	}
	return e
}

// holdsTimeStruct reports whether the Go type of c holds, at any List depth, a struct that embeds time.Time. The
// validator reads such a struct only as its Time, and every other generated type as its base.
func holdsTimeStruct(c schema.Constraint) bool {
	_, named := c.(schema.AliasConstraint)
	switch rc := schema.ResolveAlias(c).(type) {
	case schema.DateConstraint:
		return true
	case schema.TimestampConstraint:
		return named
	case schema.ListConstraint:
		return holdsTimeStruct(rc.Element())
	}
	return false
}

// rawExpr writes expr, a value of a c that [holdsTimeStruct], with each such struct as its Time. dataType is the
// Go name of the DataType that c names, directly or as its innermost element.
func (g *generator) rawExpr(c schema.Constraint, dataType, expr string) string {
	if lc, ok := c.(schema.ListConstraint); ok {
		// go/types panics when it infers the type arguments of about 50 nested calls.
		elem := g.goType(lc.Element(), dataType, "")
		return g.rawListExpr("["+elem+", any]", expr, fmt.Sprintf("func(e %s) any { return %s }", elem, g.rawExpr(lc.Element(), dataType, "e")))
	}
	if schema.ResolveAlias(c).Kind() == schema.ConstraintList {
		return expr + "." + rawMethod + "()"
	}
	return expr + ".Time"
}

// rawListExpr writes a call of rawList. typeArgs is its type arguments in brackets, or "" to infer them.
func (g *generator) rawListExpr(typeArgs, expr, raw string) string {
	g.rawLists = true
	return "rawList" + typeArgs + "(" + expr + ", " + raw + ")"
}
