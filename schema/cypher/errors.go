package cypher

import (
	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/mapping"
)

// Diagnostic codes for Neo4j DDL generation errors.
var (
	// E_NEO4J_INVALID_IDENTIFIER indicates a label setting or a schema name
	// breaks the label rule [Config.CheckLabels] judges. A label setting can
	// break it for every type, and is then reported once.
	E_NEO4J_INVALID_IDENTIFIER = mapping.InvalidIdentifier

	// E_NEO4J_UNSUPPORTED_TYPE indicates a constraint kind cannot be mapped
	// to a Neo4j property type expression.
	E_NEO4J_UNSUPPORTED_TYPE = diag.NewCode("E_NEO4J_UNSUPPORTED_TYPE")

	// E_NEO4J_UNKNOWN_PROPERTY indicates an index annotation names a property
	// the type does not have. Load-time validation refuses this on every schema
	// a public entry point returns, so the generator's re-check draws this code
	// on none of them.
	E_NEO4J_UNKNOWN_PROPERTY = diag.NewCode("E_NEO4J_UNKNOWN_PROPERTY")

	// E_NEO4J_INVALID_INDEX_TARGET indicates an index annotation names a
	// property whose type cannot carry that index: @index or @@index on a
	// non-scalar, @fulltext or @@fulltext on a non-text property, @vector on a
	// property that is not a Vector, or @vector on a Vector whose dimension is
	// outside 1 to 4096. Like [E_NEO4J_UNKNOWN_PROPERTY], this is the generator
	// re-checking what load-time validation refuses, so no schema a public entry
	// point returns draws it.
	E_NEO4J_INVALID_INDEX_TARGET = diag.NewCode("E_NEO4J_INVALID_INDEX_TARGET")
)

// Warning-severity diagnostic codes for the guarantees the output omits.
var (
	// W_NEO4J_NODE_KEY_UNSUPPORTED indicates [Config.NodeKeys] was combined
	// with [Community], which cannot hold a NODE KEY
	// constraint. The emitter falls back to the UNIQUE half — the strongest
	// primary-key enforcement Community affords — and reports this warning so the
	// substitution is visible. A warning, not an error: the fallback is correct
	// output, so failing the call would withhold a usable answer.
	W_NEO4J_NODE_KEY_UNSUPPORTED = diag.NewCode("W_NEO4J_NODE_KEY_UNSUPPORTED")

	// W_NEO4J_EDITION_CONSTRAINT_OMITTED indicates [Community] dropped
	// constraints the schema declares because the edition cannot hold
	// their kind — NOT NULL and PROPERTY_TYPE have no Community equivalent.
	// Reported once per call with a count per omitted kind, so the script's
	// reader knows which declared guarantees the database will not enforce. A
	// warning, not an error: the UNIQUE constraints that survive are correct
	// output for the edition.
	W_NEO4J_EDITION_CONSTRAINT_OMITTED = diag.NewCode("W_NEO4J_EDITION_CONSTRAINT_OMITTED")

	// W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED indicates one relation of the
	// import closure requires an edge property and another relation that writes
	// the same relationship type omits it or holds it optional. The database
	// holds one NOT NULL for every edge of the type, so the NOT NULL is omitted.
	// Reported once for each relationship type and property, naming the first
	// relation that does not require it.
	W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED = diag.NewCode("W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED")
)
