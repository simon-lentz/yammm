package neo4j

import "github.com/simon-lentz/yammm/schema"

// elementConstraint returns the constraint each element of a List or a Vector is coerced through, or nil for
// any other constraint.
func elementConstraint(c schema.Constraint) schema.Constraint {
	switch rc := schema.ResolveAlias(c).(type) {
	case schema.ListConstraint:
		return rc.Element()
	case schema.VectorConstraint:
		return schema.FloatConstraint{}
	}
	return nil
}
