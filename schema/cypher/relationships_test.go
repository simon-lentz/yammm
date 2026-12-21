package cypher_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// A NOT NULL follows only where every relation that writes the type requires the property. title is required
// in one declaration and optional in the other, so neither its NOT NULL nor its type counts as required.
func TestConstraints_RelationshipConstraintsReadEveryDeclaration(t *testing.T) {
	t.Parallel()
	const (
		since      = "CREATE CONSTRAINT `EMPLOYS_since_rel_not_null` IF NOT EXISTS FOR ()-[r:`EMPLOYS`]-() REQUIRE r.`since` IS NOT NULL"
		sinceType  = "CREATE CONSTRAINT `EMPLOYS_since_rel_type` IF NOT EXISTS FOR ()-[r:`EMPLOYS`]-() REQUIRE r.`since` IS :: DATE"
		titleType  = "CREATE CONSTRAINT `EMPLOYS_title_rel_type` IF NOT EXISTS FOR ()-[r:`EMPLOYS`]-() REQUIRE r.`title` IS :: STRING"
		amount     = "CREATE CONSTRAINT `FUNDS_amount_rel_not_null` IF NOT EXISTS FOR ()-[r:`FUNDS`]-() REQUIRE r.`amount` IS NOT NULL"
		amountType = "CREATE CONSTRAINT `FUNDS_amount_rel_type` IF NOT EXISTS FOR ()-[r:`FUNDS`]-() REQUIRE r.`amount` IS :: INTEGER"
	)
	s := loadFixture(t, "relationships")
	for name, tc := range map[string]struct {
		c    cypher.Config
		want []string
	}{
		"all properties":      {cypher.Config{}, []string{since, sinceType, titleType, amount, amountType}},
		"required properties": {cypher.Config{TypeConstraints: cypher.RequiredProperties}, []string{since, sinceType, amount, amountType}},
		"no properties":       {cypher.Config{TypeConstraints: cypher.NoProperties}, []string{since, amount}},
		"community":           {cypher.Config{Edition: cypher.Community}, nil},
	} {
		constraints, _ := constraintsOf(t, tc.c, s)
		assert.Equal(t, tc.want, relationshipStatements(constraints), name)
		if n := len(tc.want); n > 0 {
			assert.Len(t, relationshipStatements(constraints[len(constraints)-n:]), n, "%s: the relationship constraints come last", name)
		}
	}
}

// writers is a schema whose types A, B and so on each write KNOWS as one of relations gives it.
func writers(relations ...string) string {
	var src strings.Builder
	src.WriteString("schema \"s\"\n\ntype P { id String primary }\npart type Q { id String primary }\n")
	for i, relation := range relations {
		fmt.Fprintf(&src, "\ntype %c {\n\tid String primary\n\t%s\n}\n", 'A'+i, relation)
	}
	return src.String()
}

func TestConstraints_ASharedRelationshipTypeFitsEveryWriter(t *testing.T) {
	t.Parallel()
	const to = "--> KNOWS (_:many) P"
	for _, tc := range []struct {
		name      string
		relations []string
		c         cypher.Config
		want      []string
		omitted   string // what the omission warning says of the first relation that does not require since
	}{
		{
			"two types take their union",
			[]string{to + " { since Integer required }", to + " { since Float required }"},
			cypher.Config{TypeConstraints: cypher.RequiredProperties},
			[]string{"IS NOT NULL", "IS :: INTEGER | FLOAT"},
			"",
		},
		{
			"a union without type constraints",
			[]string{to + " { since Integer required }", to + " { since Float required }"},
			cypher.Config{TypeConstraints: cypher.NoProperties},
			[]string{"IS NOT NULL"},
			"",
		},
		{
			"a union follows the server's order, whatever the declared order",
			[]string{
				to + " { since Timestamp required }", to + " { since Date required }", to + " { since Float required }",
				to + " { since Integer required }", to + " { since Pattern[\"^a\"] required }", to + " { since Enum[\"x\", \"y\"] required }",
				to + " { since UUID required }", to + " { since String required }", to + " { since Boolean required }",
			},
			cypher.Config{},
			[]string{"IS NOT NULL", "IS :: BOOLEAN | STRING | INTEGER | FLOAT | DATE | ZONED DATETIME"},
			"",
		},
		{
			"a property no relation requires",
			[]string{to + " { since Date }", to + " { since String }"},
			cypher.Config{},
			[]string{"IS :: STRING | DATE"},
			"",
		},
		{
			"a relation without the property",
			[]string{to + " { since Date required }", to},
			cypher.Config{},
			[]string{"IS :: DATE"},
			`declared on type "B" does not declare it`,
		},
		{
			"a composition under an association's name",
			[]string{to + " { since Date required }", "*-> KNOWS (_:many) Q"},
			cypher.Config{},
			[]string{"IS :: DATE"},
			`declared on type "B" does not declare it`,
		},
		{
			"no type either where the type does not require the property",
			[]string{to + " { since Date required }", to + " { since Date }", to + " { since Date required }"},
			cypher.Config{TypeConstraints: cypher.RequiredProperties},
			nil, `declared on type "B" holds it optional`,
		},
		{
			"a union keeps the warning",
			[]string{to + " { since Date required }", to + " { since String }", to + " { since Integer required }"},
			cypher.Config{},
			[]string{"IS :: STRING | INTEGER | DATE"},
			`declared on type "B" holds it optional`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			constraints, warnings := constraintsOf(t, tc.c, loadString(t, writers(tc.relations...)))
			var got []string
			for _, statement := range relationshipStatements(constraints) {
				_, required, ok := strings.Cut(statement, " FOR ()-[r:`KNOWS`]-() REQUIRE r.`since` ")
				assert.True(t, ok, statement)
				got = append(got, required)
			}
			assert.Equal(t, tc.want, got)
			if tc.omitted == "" {
				assert.Empty(t, warnings)
				return
			}
			if assert.Len(t, warnings, 1) {
				assert.Equal(t, cypher.W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED, warnings[0].Code())
				assert.Contains(t, warnings[0].Message(), tc.omitted)
			}
		})
	}
}

func TestConstraints_TheOmissionWarningPointsAtBothDeclarations(t *testing.T) {
	t.Parallel()
	s := loadString(t, writers(
		"--> KNOWS (_:many) P { since Date required }",
		"--> KNOWS (_:many) P { since Date }",
		"--> KNOWS (_:many) P { since Date required }",
	))
	_, warnings := constraintsOf(t, cypher.Config{}, s)
	require.Len(t, warnings, 1)
	w := warnings[0]
	assert.Equal(t, diagnostic.Warning, w.Severity())
	lineCol := func(span location.Span) string { return fmt.Sprintf("%d:%d", span.Start.Line, span.Start.Column) }
	assert.Equal(t, "13:25", lineCol(w.Span()), "B's declaration of since")
	if assert.Len(t, w.Related(), 1) {
		assert.Equal(t, "8:25", lineCol(w.Related()[0].Span), "A's declaration of since")
		assert.Equal(t, "declared required here", w.Related()[0].Message)
	}
	assert.ElementsMatch(t, []diagnostic.Detail{
		{Key: diagnostic.DetailKeyFormat, Value: "neo4j"},
		{Key: diagnostic.DetailKeyRelation, Value: "KNOWS"},
		{Key: diagnostic.DetailKeyProperty, Value: "since"},
	}, w.Details())
}

// Person inherits KNOWS from the imported type lib.Contact, which declares it.
func TestConstraints_TheOmissionWarningNamesAnImportedOwnerAsTheSchemaReadsIt(t *testing.T) {
	t.Parallel()
	_, warnings := constraintsOf(t, cypher.Config{}, loadFixture(t, "imports/main"))
	require.Len(t, warnings, 1)
	assert.Equal(t, cypher.W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED, warnings[0].Code())
	assert.Contains(t, warnings[0].Message(), `declared on type "lib.Contact" does not declare it`)
}
