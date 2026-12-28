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

// writers is a schema whose types A, B and so on each write KNOWS as one of relations gives it.
func writers(relations ...string) string {
	var src strings.Builder
	src.WriteString("schema \"s\"\n\ntype P { id String primary }\npart type Q { id String primary }\n")
	for i, relation := range relations {
		fmt.Fprintf(&src, "\ntype %c {\n\tid String primary\n\t%s\n}\n", 'A'+i, relation)
	}
	return src.String()
}

func TestGraphType_ASharedRelationshipTypeFitsEveryWriter(t *testing.T) {
	t.Parallel()
	const to = "--> KNOWS (_:many) P"
	for _, tc := range []struct {
		name      string
		relations []string
		want      string // the rule of since, or "" for none
		omitted   string // what the omission warning says of the first relation that does not require since
	}{
		{
			"two types take their union",
			[]string{to + " { since Integer required }", to + " { since Float required }"},
			"INTEGER NOT NULL | FLOAT NOT NULL",
			"",
		},
		{
			"a union follows the server's order, whatever the declared order",
			[]string{
				to + " { since Timestamp required }", to + " { since Date required }", to + " { since Float required }",
				to + " { since Integer required }", to + " { since Pattern[\"^a\"] required }", to + " { since Enum[\"x\", \"y\"] required }",
				to + " { since UUID required }", to + " { since String }", to + " { since Boolean required }",
			},
			"BOOLEAN | STRING | INTEGER | FLOAT | DATE | ZONED DATETIME",
			`declared on type "H" holds it optional`,
		},
		{
			"a property no relation requires",
			[]string{to + " { since Date }", to + " { since String }"},
			"STRING | DATE",
			"",
		},
		{
			"a relation without the property",
			[]string{to + " { since Date required }", to},
			"DATE",
			`declared on type "B" does not declare it`,
		},
		{
			"a union keeps the warning",
			[]string{to + " { since Date required }", to + " { since String }", to + " { since Integer required }"},
			"STRING | INTEGER | DATE",
			`declared on type "B" holds it optional`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			elements, warnings := graphTypeOf(t, cypher.Config{}, loadString(t, writers(tc.relations...)))
			assert.Equal(t, []string{"()-[:`KNOWS` => {`since` :: " + tc.want + "}]->(:`s__P` =>)"}, patterns(t, elements, "RELATIONSHIP"))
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

func TestGraphType_ACompositionMakesASharedEdgePropertyOptional(t *testing.T) {
	t.Parallel()
	elements, warnings := graphTypeOf(t, cypher.Config{}, loadString(t, writers("--> KNOWS (_:many) P { since Date required }", "*-> KNOWS (_:many) Q")))
	assert.Equal(t, []string{"()-[:`KNOWS` => {`since` :: DATE}]->()"}, patterns(t, elements, "RELATIONSHIP"))
	if assert.Len(t, warnings, 1) {
		assert.Contains(t, warnings[0].Message(), `declared on type "B" does not declare it`)
	}
}

// The server takes one label at an end, and refuses an element that states no rule.
func TestGraphType_AnEndWithSeveralTypesStaysOpen(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, src string
		want      []string
	}{
		{
			"one type at each end",
			"type A {\n id String primary\n --> R (_) A\n}\n",
			[]string{"(:`s__A` =>)-[:`R` =>]->(:`s__A` =>)"},
		},
		{
			"two sources",
			"type A {\n id String primary\n --> R (_) A\n}\ntype B {\n id String primary\n --> R (_) A\n}\n",
			[]string{"()-[:`R` =>]->(:`s__A` =>)"},
		},
		{
			"two sources that inherit one relation",
			"abstract type Q {\n id String primary\n --> R (_) A\n}\ntype A extends Q { }\ntype B extends Q { }\n",
			[]string{"()-[:`R` =>]->(:`s__A` =>)"},
		},
		{
			"two targets",
			"type A {\n id String primary\n *-> R (_:many) P\n --> S (_) A { x String }\n}\npart type P {\n k String primary\n *-> R (_:many) P\n}\n",
			[]string{"(:`s__A` =>)-[:`S` => {`x` :: STRING}]->(:`s__A` =>)", "()-[:`R` =>]->(:`s__P` =>)"},
		},
		{
			"several at both",
			"type A {\n id String primary\n --> R (_) A\n}\ntype B {\n id String primary\n --> R (_) B\n}\n",
			nil,
		},
		{
			"several at both, and a property",
			"type A {\n id String primary\n --> R (_) A { x String required }\n}\ntype B {\n id String primary\n --> R (_) B { x String required }\n}\n",
			[]string{"()-[:`R` => {`x` :: STRING NOT NULL}]->()"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			elements, _ := graphTypeOf(t, cypher.Config{}, loadString(t, "schema \"s\"\n"+tc.src))
			assert.Equal(t, tc.want, patterns(t, elements, "RELATIONSHIP"))
		})
	}
}

func TestGraphType_TheOmissionWarningPointsAtBothDeclarations(t *testing.T) {
	t.Parallel()
	s := loadString(t, writers(
		"--> KNOWS (_:many) P { since Date required }",
		"--> KNOWS (_:many) P { since Date }",
		"--> KNOWS (_:many) P { since Date required }",
	))
	_, warnings := graphTypeOf(t, cypher.Config{}, s)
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
func TestGraphType_TheOmissionWarningNamesAnImportedOwnerAsTheSchemaReadsIt(t *testing.T) {
	t.Parallel()
	_, warnings := graphTypeOf(t, cypher.Config{}, loadFixture(t, "imports/main"))
	require.Len(t, warnings, 1)
	assert.Equal(t, cypher.W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED, warnings[0].Code())
	assert.Contains(t, warnings[0].Message(), `declared on type "lib.Contact" does not declare it`)
}
