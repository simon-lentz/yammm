package graph

import (
	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/diagnosticbuild"
)

var (
	// E_DUPLICATE_PK indicates one primary key stated by two root instances of one type.
	E_DUPLICATE_PK = diagnosticbuild.E_DUPLICATE_PK

	// E_UNRESOLVED_REQUIRED indicates a required association is unresolved.
	E_UNRESOLVED_REQUIRED = diagnostic.NewCode("E_UNRESOLVED_REQUIRED")

	// E_GRAPH_INVALID_COMPOSITION indicates a part type with a primary key added to a graph directly.
	E_GRAPH_INVALID_COMPOSITION = diagnostic.NewCode("E_GRAPH_INVALID_COMPOSITION")

	// E_GRAPH_MISSING_PK indicates an instance added at a root whose type has no primary key.
	E_GRAPH_MISSING_PK = diagnostic.NewCode("E_GRAPH_MISSING_PK")

	// E_GRAPH_CARDINALITY indicates a (one) association holding more than one record, after a merge at
	// [Graph.AddOrMerge] or in a .ys document.
	E_GRAPH_CARDINALITY = diagnostic.NewCode("E_GRAPH_CARDINALITY")
)
