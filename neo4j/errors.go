package neo4j

import (
	"errors"

	"github.com/simon-lentz/yammm/diagnostic"
)

// E_NEO4J_INVALID_REMOTE_OBJECT indicates a remote row [Diff] cannot plan from: a row with no name or no type,
// one whose entity type is not NODE or RELATIONSHIP in any case, two rows of one kind under one name, or a
// constraint that lacks a value the server reports for each of its kind.
var E_NEO4J_INVALID_REMOTE_OBJECT = diagnostic.NewCode("E_NEO4J_INVALID_REMOTE_OBJECT")

var (
	// ErrUnsupportedListElem is the class of the refusal of a list whose element Neo4j cannot store in a
	// list, such as a nested collection.
	ErrUnsupportedListElem = errors.New("neo4j: unsupported list element type")

	// ErrUnrepresentable marks a value that a query builder or [CoerceParams] refuses, and separates it from a
	// caller's own error, such as a zero snapshot. Match it with errors.Is. The package doc's Write Surface
	// section lists the values.
	ErrUnrepresentable = errors.New("neo4j: the value cannot be stored as held")

	// ErrZeroSnapshot is the error [NodeQueries], [EdgeQueries] and [UnresolvedEdgeQueries] return for a zero
	// [github.com/simon-lentz/yammm/graph.Snapshot].
	ErrZeroSnapshot = errors.New("neo4j: zero snapshot")
)
