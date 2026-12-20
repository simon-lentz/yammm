package cypher_test

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema/cypher"
)

func TestQuoteIdentifier(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "`book_catalog__Publisher`", cypher.QuoteIdentifier("book_catalog__Publisher"))
	assert.Equal(t, "`MATCH`", cypher.QuoteIdentifier("MATCH"))
	assert.Equal(t, "`a``b`", cypher.QuoteIdentifier("a`b"))
}

// The label takes the name of the schema that declares the type.
func TestConfig_Label(t *testing.T) {
	t.Parallel()
	place, ok := loadFixture(t, "imports/main").ResolveTypeName("lib.Place")
	require.True(t, ok)
	assert.Equal(t, "lib__Place", cypher.Config{}.Label(place))
	assert.Equal(t, "lib_Place", cypher.Config{LabelSeparator: "_"}.Label(place))
	assert.Equal(t, "app_lib__Place", cypher.Config{LabelPrefix: "app_"}.Label(place))
}

// Schema "a__B" writes a__B__C for its type C, which schema "a" writes for its type B__C. Each generator
// returns the refusal CheckIdentifiers does, and a setting's break is reported once, whatever the number of types.
func TestConfig_ARefusedIdentifierStopsEveryGenerator(t *testing.T) {
	t.Parallel()
	two := "\n\ntype C {\n\tid String primary\n\tmatch String required @index\n}\n\ntype D {\n\tid String primary\n}\n"
	for _, tc := range []struct {
		c              cypher.Config
		schemaName     string
		message        string
		reason, atName string
	}{
		{
			cypher.Config{},
			"a__B",
			`schema "a__B" composes no node label: the separator "__" occurs in the name or runs into it from the name's end, so the label reads two ways`,
			`the separator "__" occurs in the name or runs into it from the name's end, so the label reads two ways`, "a__B",
		},
		{
			cypher.Config{LabelPrefix: "9"},
			"g",
			`label prefix "9" and separator "__" compose no node label: the prefix is not an ASCII letter or underscore followed by ASCII letters, digits and underscores`,
			"the prefix is not an ASCII letter or underscore followed by ASCII letters, digits and underscores", "",
		},
		{
			cypher.Config{LabelSeparator: "-"},
			"g",
			`label prefix "" and separator "-" compose no node label: the separator is not ASCII letters, digits and underscores`,
			"the separator is not ASCII letters, digits and underscores", "",
		},
	} {
		s := loadString(t, "schema \""+tc.schemaName+"\""+two)
		want := tc.c.CheckIdentifiers(s)
		issues := slices.Collect(diagtest.Failures(t, want).Issues())
		require.Len(t, issues, 1)
		assert.Equal(t, cypher.E_NEO4J_INVALID_IDENTIFIER, issues[0].Code())
		assert.Equal(t, tc.message, issues[0].Message())
		details := []diag.Detail{{Key: diag.DetailKeyFormat, Value: "neo4j"}, {Key: diag.DetailKeyDetail, Value: tc.reason}}
		if tc.atName != "" {
			details = append(details, diag.Detail{Key: diag.DetailKeySchemaName, Value: tc.atName})
		}
		assert.ElementsMatch(t, details, issues[0].Details())

		constraints, err := tc.c.Constraints(s, cypher.WithWarnings(func(is diag.Issue) {
			t.Errorf("Constraints judged on past the refusal: %v", is)
		}))
		assert.Nil(t, constraints)
		assert.Equal(t, want, err)
		indexes, err := tc.c.Indexes(s)
		assert.Nil(t, indexes)
		assert.Equal(t, want, err)
	}
}
