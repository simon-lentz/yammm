package cypher

import (
	"fmt"

	"github.com/simon-lentz/yammm/schema"
)

// PropertyType returns the Neo4j property type that holds a value of c, as a [Constraint]'s TypeExpr spells
// it: "STRING", or "LIST<STRING NOT NULL>" for a List. A Vector is "LIST<FLOAT NOT NULL>", whatever its
// dimension. Neo4j has no nested collection type, so a List of Lists or of Vectors is a plain error. It
// panics on a nil c.
func PropertyType(c schema.Constraint) (string, error) {
	if c == nil {
		panic("cypher.PropertyType: nil Constraint")
	}
	switch c := schema.ResolveAlias(c).(type) {
	case schema.ListConstraint:
		element := schema.ResolveAlias(c.Element())
		t, ok := scalarType(element)
		if !ok {
			return "", fmt.Errorf("list element kind %v", element.Kind())
		}
		return "LIST<" + t + " NOT NULL>", nil
	case schema.VectorConstraint:
		// The write path sends a list of floats, which Neo4j 2026's native VECTOR type refuses.
		return "LIST<FLOAT NOT NULL>", nil
	default:
		t, ok := scalarType(c)
		if !ok {
			return "", fmt.Errorf("constraint kind %v", c.Kind())
		}
		return t, nil
	}
}

// scalarType returns the Neo4j type of a resolved constraint, and false for a collection.
func scalarType(c schema.Constraint) (string, bool) {
	//exhaustive:enforce
	switch c.Kind() {
	case schema.ConstraintString, schema.ConstraintUUID, schema.ConstraintEnum, schema.ConstraintPattern:
		return "STRING", true
	case schema.ConstraintInteger:
		return "INTEGER", true
	case schema.ConstraintFloat:
		return "FLOAT", true
	case schema.ConstraintBoolean:
		return "BOOLEAN", true
	case schema.ConstraintTimestamp:
		return "ZONED DATETIME", true
	case schema.ConstraintDate:
		return "DATE", true
	case schema.ConstraintVector, schema.ConstraintList, schema.ConstraintAlias:
	}
	return "", false
}
