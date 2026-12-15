package cypher

import (
	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/mapping"
)

var (
	// E_NEO4J_INVALID_IDENTIFIER indicates a label setting, a schema name or a stored name breaks the rule
	// [Config.CheckIdentifiers] judges.
	E_NEO4J_INVALID_IDENTIFIER = mapping.InvalidIdentifier

	// E_NEO4J_UNSUPPORTED_TYPE indicates a List property whose element is a List or a Vector, which Neo4j
	// cannot store in a list.
	E_NEO4J_UNSUPPORTED_TYPE = diag.NewCode("E_NEO4J_UNSUPPORTED_TYPE")

	// E_NEO4J_UNKNOWN_PROPERTY indicates an index annotation names a property the type does not have. A load
	// refuses such a schema, so no loaded schema draws it.
	E_NEO4J_UNKNOWN_PROPERTY = diag.NewCode("E_NEO4J_UNKNOWN_PROPERTY")

	// E_NEO4J_INVALID_INDEX_TARGET indicates an index annotation names a property whose type cannot carry
	// that index. A load refuses such a schema, so no loaded schema draws it.
	E_NEO4J_INVALID_INDEX_TARGET = diag.NewCode("E_NEO4J_INVALID_INDEX_TARGET")
)

var (
	// W_NEO4J_NODE_KEY_UNSUPPORTED indicates [Config.NodeKeys] was combined with [Community], which cannot
	// hold a NODE KEY constraint. Each primary key gets UNIQUE instead.
	W_NEO4J_NODE_KEY_UNSUPPORTED = diag.NewCode("W_NEO4J_NODE_KEY_UNSUPPORTED")

	// W_NEO4J_EDITION_CONSTRAINT_OMITTED indicates [Community] dropped constraints of a kind the edition
	// cannot hold. It is reported once per call with a count per omitted kind.
	W_NEO4J_EDITION_CONSTRAINT_OMITTED = diag.NewCode("W_NEO4J_EDITION_CONSTRAINT_OMITTED")

	// W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED indicates one relation requires an edge property and another
	// that writes the same relationship type omits it or holds it optional, so the type's NOT NULL is
	// omitted. It is reported once for each relationship type and property, naming the first relation that
	// does not require it.
	W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED = diag.NewCode("W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED")
)
