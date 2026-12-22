package snapshot

import (
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/value"
	"github.com/simon-lentz/yammm/schema"
)

// wireFloat marks a float so it is written with a float indicator (".", "e" or "E"). Without it a whole float
// reads back as an int64 at every position but a Float or a Vector element.
type wireFloat float64

// MarshalJSON writes the text the stored-value order ranks. A held float is finite.
func (f wireFloat) MarshalJSON() ([]byte, error) {
	return value.AppendWrittenFloat(nil, float64(f)), nil
}

// typeByWireID resolves a schema name and a type name in the closure of s, which is not zero. A lookup by
// type name alone would bind one of two same-named types to the other.
func typeByWireID(s schema.Schema, schemaName, name string) (schema.Type, bool) {
	for cs := range s.Closure() {
		if cs.Name() != schemaName {
			continue
		}
		if t, ok := cs.Type(name); ok {
			return t, true
		}
	}
	return schema.Type{}, false
}

// wireProps clones props and rewrites each value under its constraint. A nil map stays nil, which is written
// as null.
func wireProps(props immutable.Properties, t schema.Type) map[string]any {
	m := props.Clone()
	for name, v := range m {
		if prop, found := t.Property(name); found {
			m[name] = wireValue(v, prop.Constraint())
		}
	}
	return m
}

// wireEdgeProps is wireProps for edge properties, whose constraints hang off the relation.
func wireEdgeProps(props immutable.Properties, rel schema.Relation) map[string]any {
	m := props.Clone()
	for name, v := range m {
		if p, found := rel.Property(name); found {
			m[name] = wireValue(v, p.Constraint())
		}
	}
	return m
}

// wireValue rewrites one cloned value under its constraint: a temporal or UUID value to its canonical text,
// and a List element by element. Any other value passes through, its floats marked.
func wireValue(v any, c schema.Constraint) any {
	if v == nil {
		return v
	}
	if c == nil {
		return wireUnconstrained(v)
	}
	resolved := schema.ResolveAlias(c)
	//exhaustive:enforce
	switch resolved.Kind() {
	case schema.ConstraintList:
		lc, ok := resolved.(schema.ListConstraint)
		if !ok {
			return v
		}
		elems, ok := v.([]any)
		if !ok {
			return wireUnconstrained(v)
		}
		elem := lc.Element()
		for i, e := range elems {
			elems[i] = wireValue(e, elem)
		}
		return elems
	case schema.ConstraintTimestamp, schema.ConstraintDate, schema.ConstraintUUID:
		return wireCanonical(v, resolved)
	case schema.ConstraintString, schema.ConstraintInteger, schema.ConstraintFloat, schema.ConstraintBoolean,
		schema.ConstraintEnum, schema.ConstraintPattern, schema.ConstraintVector, schema.ConstraintAlias:
		return wireUnconstrained(v)
	}
	return wireUnconstrained(v)
}

// wireCanonical renders a temporal or UUID value in the one form its kind stores. A value the constraint
// cannot render, which only a document can hold, passes through, so what Unmarshal reads stays writable.
func wireCanonical(v any, c schema.Constraint) any {
	canonical, err := value.Canonical(v, c)
	if err != nil {
		return wireUnconstrained(v)
	}
	return canonical
}

// wireUnconstrained marks every float in v, so the document states the Go type the snapshot holds: a whole
// float under an Integer is written 5.0, and the Integer check refuses it when read.
func wireUnconstrained(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, e := range t {
			t[k] = wireUnconstrained(e)
		}
		return t
	case []any:
		for i, e := range t {
			t[i] = wireUnconstrained(e)
		}
		return t
	case float64:
		return wireFloat(t)
	}
	return v
}
