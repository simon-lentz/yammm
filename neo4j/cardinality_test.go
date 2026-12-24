package neo4j_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// Each non-abstract type of the closure has its own part, an inherited association included. A (many)
// association and a composition have none.
func TestCardinalityQuery_CountsEachOneAssociationOfTheClosure(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"main.yammm": []byte(`schema "main"

import "lib" as lib

type Holder extends lib.Kept {
	id String primary
	--> AT (one) lib.Slot
	--> NEAR (_:many) lib.Slot
	*-> BOX (_:one) Box
}

part type Box {
	size Integer required
}
`),
		"lib.yammm": []byte(`schema "lib"

abstract type Kept {
	--> KEEPER (_) Slot
}

type Slot {
	day Date primary
	--> NEXT (_:one) Slot
}
`),
	}, "main.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	require.NoError(t, err)
	part := func(label, relType string) string {
		return "MATCH (s:`" + label + "`) WHERE COUNT { (s)-[:`" + relType + "`]->() } > 1\n" +
			"WITH count(s) AS sources\n" +
			"RETURN '" + label + "' AS label, '" + relType + "' AS type, sources"
	}
	got, err := neo4j.CardinalityQuery(cypher.Config{LabelPrefix: "x_", Edition: cypher.Community}, s)
	require.NoError(t, err)
	assert.Equal(t, part("x_main__Holder", "AT")+"\nUNION ALL\n"+
		part("x_main__Holder", "KEEPER")+"\nUNION ALL\n"+part("x_lib__Slot", "NEXT"), got)
}

func TestCardinalityQuery_IsEmptyWithNoOneAssociation(t *testing.T) {
	t.Parallel()
	got, err := neo4j.CardinalityQuery(cypher.Config{}, loadFixture(t, "store"))
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestCardinalityQuery_RefusesWhatEdgeQueriesDoes(t *testing.T) {
	t.Parallel()
	s := loadString(t, "schema \"geo__Regions\"\n\ntype A {\n\tid String primary\n}\n")
	_, err := neo4j.CardinalityQuery(cypher.Config{Edition: 9}, s)
	require.EqualError(t, err, "neo4j.CardinalityQuery: Config.Edition is Edition(9): want Enterprise or Community")
	_, err = neo4j.CardinalityQuery(cypher.Config{}, s)
	require.ErrorIs(t, err, cypher.E_NEO4J_INVALID_IDENTIFIER)
	assert.PanicsWithValue(t, "neo4j.CardinalityQuery: zero Schema", func() {
		_, _ = neo4j.CardinalityQuery(cypher.Config{}, schema.Schema{})
	})
}
