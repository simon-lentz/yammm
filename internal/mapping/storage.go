package mapping

import (
	"fmt"

	"github.com/simon-lentz/yammm/schema"
)

// ComposedKeyProp is the property that holds a part node's composed path, its identity. A part's declared
// primary key is unique among its siblings alone, so it cannot key the node. No declared property begins with
// an underscore, so the name cannot collide.
const ComposedKeyProp = "_composed_key"

// ListElementType returns the Neo4j type name of a list element inside LIST<...>, such as "STRING NOT NULL".
// For an element kind Neo4j cannot store in a list, the error names the kind and no package, so that each
// caller reports it under its own.
func ListElementType(c schema.Constraint) (string, error) {
	c = schema.ResolveAlias(c)
	//exhaustive:enforce
	switch c.Kind() {
	case schema.KindString, schema.KindUUID, schema.KindEnum, schema.KindPattern:
		return "STRING NOT NULL", nil
	case schema.KindInteger:
		return "INTEGER NOT NULL", nil
	case schema.KindFloat:
		return "FLOAT NOT NULL", nil
	case schema.KindBoolean:
		return "BOOLEAN NOT NULL", nil
	case schema.KindTimestamp:
		return "ZONED DATETIME NOT NULL", nil
	case schema.KindDate:
		return "DATE NOT NULL", nil
	case schema.KindVector, schema.KindList, schema.KindAlias:
		return "", fmt.Errorf("list element kind %v", c.Kind())
	default:
		return "", fmt.Errorf("unknown list element kind %v", c.Kind())
	}
}

// The type strings SHOW CONSTRAINTS and SHOW INDEXES report for the kinds the DSL declares, and the one a
// kind outside its enum renders as.
const (
	Uniqueness            = "UNIQUENESS"
	NodePropertyExistence = "NODE_PROPERTY_EXISTENCE"
	NodePropertyType      = "NODE_PROPERTY_TYPE"
	NodeKey               = "NODE_KEY"

	RelationshipPropertyExistence = "RELATIONSHIP_PROPERTY_EXISTENCE"
	RelationshipPropertyType      = "RELATIONSHIP_PROPERTY_TYPE"

	Range    = "RANGE"
	Vector   = "VECTOR"
	Fulltext = "FULLTEXT"

	UnknownRemoteType = "UNKNOWN"
)

// DeclarableConstraintTypes returns the remote types of the constraint kinds an edition can hold. Community
// holds uniqueness alone. The generator's edition filter and the diff's declarability gate both read it, so
// the desired side and the owned actual side agree.
func DeclarableConstraintTypes(community bool) []string {
	if community {
		return []string{Uniqueness}
	}
	return []string{
		Uniqueness, NodePropertyExistence, NodePropertyType, NodeKey,
		RelationshipPropertyExistence, RelationshipPropertyType,
	}
}

// RelationshipConstraintType reports whether remoteType is a constraint kind on a relationship type.
func RelationshipConstraintType(remoteType string) bool {
	return remoteType == RelationshipPropertyExistence || remoteType == RelationshipPropertyType
}

// IndexTypes returns the remote types of the index kinds the DSL declares.
func IndexTypes() []string {
	return []string{Range, Vector, Fulltext}
}
