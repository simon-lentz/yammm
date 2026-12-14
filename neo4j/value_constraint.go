package neo4j

import "github.com/simon-lentz/yammm/schema"

// propertyConstraint returns a declared property's constraint, or nil for an undeclared name or a zero type.
func propertyConstraint(t schema.Type, name string) schema.Constraint {
	if t.IsZero() {
		return nil
	}
	p, ok := t.Property(name)
	if !ok {
		return nil
	}
	return p.Constraint()
}

// elementConstraint returns the constraint each element of a List or a Vector is coerced through, or nil for
// any other constraint.
func elementConstraint(c schema.Constraint) schema.Constraint {
	if c == nil {
		return nil
	}
	switch rc := schema.ResolveAlias(c).(type) {
	case schema.ListConstraint:
		return rc.Element()
	case schema.VectorConstraint:
		return schema.FloatConstraint{}
	}
	return nil
}
