package cypher

import "github.com/simon-lentz/yammm/diagnostic"

var (
	// E_NEO4J_INVALID_IDENTIFIER indicates a label setting, a schema name or a stored name breaks the rule
	// [Config.CheckIdentifiers] judges.
	E_NEO4J_INVALID_IDENTIFIER = diagnostic.NewCode("E_NEO4J_INVALID_IDENTIFIER")

	// E_NEO4J_UNSUPPORTED_TYPE indicates a property of a type Neo4j cannot store: a List whose element is a
	// List or a Vector, or a Vector past 4,096 numbers.
	E_NEO4J_UNSUPPORTED_TYPE = diagnostic.NewCode("E_NEO4J_UNSUPPORTED_TYPE")
)

var (
	// W_NEO4J_NODE_KEY_UNSUPPORTED indicates [Config.NodeKeys] was combined with [Community], which cannot
	// hold a NODE KEY constraint. Each primary key gets UNIQUE instead.
	W_NEO4J_NODE_KEY_UNSUPPORTED = diagnostic.NewCode("W_NEO4J_NODE_KEY_UNSUPPORTED")

	// W_NEO4J_EDITION_CONSTRAINT_OMITTED indicates [Community] dropped constraints of a kind the edition
	// cannot hold. It is reported once per call with a count per omitted kind.
	W_NEO4J_EDITION_CONSTRAINT_OMITTED = diagnostic.NewCode("W_NEO4J_EDITION_CONSTRAINT_OMITTED")

	// W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED indicates one relation requires an edge property and another
	// that writes the same relationship type omits it or holds it optional, so the type's NOT NULL is
	// omitted. It is reported once for each relationship type and property, naming the first relation that
	// does not require it.
	W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED = diagnostic.NewCode("W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED")
)
