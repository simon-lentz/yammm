package neo4j

import (
	"errors"
	"testing"

	"github.com/simon-lentz/yammm/schema/cypher"
)

// The CLI exposes --separator, and without the gate a bad one draws no diagnostic before the server's
// refusal.
func TestCheckIdentifiers_GatesEveryEmitter(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "indexes.yammm")
	a := cypher.Config{LabelSeparator: "-"}

	t.Run("indexes", func(t *testing.T) {
		t.Parallel()
		got, err := a.Indexes(s)
		assertGated(t, got == nil, errors.Is(err, cypher.E_NEO4J_INVALID_IDENTIFIER), err)
	})
	t.Run("constraints", func(t *testing.T) {
		t.Parallel()
		got, err := a.Constraints(s)
		assertGated(t, got == nil, errors.Is(err, cypher.E_NEO4J_INVALID_IDENTIFIER), err)
	})
	t.Run("shape", func(t *testing.T) {
		t.Parallel()
		got, err := shapeFor(a, s)
		assertGated(t, got == nil, errors.Is(err, cypher.E_NEO4J_INVALID_IDENTIFIER), err)
	})
}

func assertGated(t *testing.T, gotNil, hasCode bool, err error) {
	t.Helper()
	if !hasCode {
		t.Errorf("want E_NEO4J_INVALID_IDENTIFIER for a label the separator made illegal, got: %v", err)
	}
	if !gotNil {
		t.Error("an invalid label must suppress emission, not be emitted into Cypher the server rejects")
	}
}

func TestOwnership_NilOwnsNothing(t *testing.T) {
	t.Parallel()
	var owned *cypher.Ownership
	got := diff(cypher.Config{}, nil, []cypher.Index{{Name: "i", Kind: cypher.IndexRange, Label: "app__T", Properties: []string{"x"}}}, nil, []RemoteIndex{{
		Name: "i", Type: "RANGE", EntityType: "NODE",
		LabelsOrTypes: []string{"app__T"}, Properties: []string{"x"},
	}}, owned).Indexes
	// A taken name blocks whatever is owned, so the holder still makes the declaration a drift.
	wantCounts(t, got, 0, 1, 0, 0, 0)

	free := diff(cypher.Config{}, nil, []cypher.Index{{Name: "i", Kind: cypher.IndexRange, Label: "app__T", Properties: []string{"x"}}}, nil, nil, owned).Indexes
	wantCounts(t, free, 0, 0, 1, 0, 0)
}
