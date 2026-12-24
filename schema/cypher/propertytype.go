package cypher

import (
	"fmt"
	"strconv"

	"github.com/simon-lentz/yammm/schema"
)

// maxVectorDimension is the server's limit on a VECTOR, below a schema's own.
const maxVectorDimension = 4096

// PropertyType returns the Neo4j property type that holds a value of c, as an [ElementProperty]'s TypeExpr
// spells it: "STRING", "LIST<STRING NOT NULL>" for a List, or "VECTOR<FLOAT NOT NULL>(768)" for a Vector[768]. A type
// that Neo4j cannot store, a List of Lists or of Vectors or a Vector past 4,096 numbers, is a plain error. It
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
		if c.Dimension() > maxVectorDimension {
			return "", fmt.Errorf("vector dimension %d exceeds the %d that Neo4j stores", c.Dimension(), maxVectorDimension)
		}
		return "VECTOR<FLOAT NOT NULL>(" + strconv.Itoa(c.Dimension()) + ")", nil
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
