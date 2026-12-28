package cypher_test

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// The abstract_types and inheritance goldens hold no element for their abstract types.
func TestGraphType_Golden(t *testing.T) {
	t.Parallel()
	for _, fixture := range []string{
		"abstract_types", "aliases", "basic", "composite_pk", "enum_pattern", "inheritance", "list_properties",
		"multiple_types", "part_types", "relationships",
	} {
		t.Run(fixture, func(t *testing.T) {
			t.Parallel()
			elements, _ := graphTypeOf(t, cypher.Config{}, loadFixture(t, fixture))
			yammmtest.GoldenJSON(t, "graphtype_"+fixture, elements)
		})
	}
}

// A schema's construction is where map iteration could decide an order, so each run loads the source again.
func TestGraphType_DeterministicAcrossLoads(t *testing.T) {
	t.Parallel()
	for _, fixture := range []string{"multiple_types", "relationships"} {
		first, _ := graphTypeOf(t, cypher.Config{}, loadFixture(t, fixture))
		for range 5 {
			next, _ := graphTypeOf(t, cypher.Config{}, loadFixture(t, fixture))
			assert.Equal(t, first, next)
		}
	}
}

func TestGraphType_AnElementChanges(t *testing.T) {
	t.Parallel()
	const change = "CYPHER 25 ALTER CURRENT GRAPH TYPE "
	for _, tc := range []struct {
		element           cypher.Element
		altered, dropping string
	}{
		{
			cypher.Element{
				EntityType: "NODE", LabelOrType: "we`ird",
				Properties: []cypher.ElementProperty{
					{Name: "a b", TypeExpr: "STRING | INTEGER", Required: true},
					{Name: "c", TypeExpr: "STRING | INTEGER"},
					{Name: "d", TypeExpr: "INTEGER|LIST<STRING NOT NULL | FLOAT NOT NULL>| DATE", Required: true},
				},
			},
			"(:`we``ird` => {`a b` :: STRING NOT NULL | INTEGER NOT NULL, `c` :: STRING | INTEGER, `d` :: INTEGER NOT NULL | LIST<STRING NOT NULL | FLOAT NOT NULL> NOT NULL | DATE NOT NULL})",
			"(:`we``ird` =>)",
		},
		{
			cypher.Element{EntityType: "RELATIONSHIP", LabelOrType: "R", Source: "A", Target: "B", Properties: []cypher.ElementProperty{{Name: "l", TypeExpr: "LIST<STRING NOT NULL>"}}},
			"(:`A` =>)-[:`R` => {`l` :: LIST<STRING NOT NULL>}]->(:`B` =>)",
			"()-[:`R` =>]->()",
		},
		{
			cypher.Element{EntityType: "RELATIONSHIP", LabelOrType: "R", Target: "B"},
			"()-[:`R` =>]->(:`B` =>)",
			"()-[:`R` =>]->()",
		},
	} {
		assert.Equal(t, change+"ALTER { "+tc.altered+" }", tc.element.AlterStatement())
		assert.Equal(t, change+"DROP { "+tc.dropping+" }", tc.element.DropStatement())
	}
	assert.Equal(t, change+"DROP { ()-[:`R` =>]->() }", cypher.DropElementStatement("relationship", "R"))
}

const edgeOmitted = `warning W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED edge property "title" of relationship type "EMPLOYS" is required in one declaration, and the relation EMPLOYS declared on type "Company" holds it optional; one relationship type holds one NOT NULL for every edge, so its NOT NULL is omitted`

func TestGraphType_WarnsOfWhatTheSchemaOrTheEditionLeavesOut(t *testing.T) {
	t.Parallel()
	const omitted = "warning W_NEO4J_EDITION_CONSTRAINT_OMITTED the target Neo4j edition has no graph type; omitting "
	abstract := loadString(t, "schema \"empty\"\n\nabstract type Base {\n\tid String primary\n}\n")
	multiple, relationships := loadFixture(t, "multiple_types"), loadFixture(t, "relationships")
	community := cypher.Config{Edition: cypher.Community}
	for _, tc := range []struct {
		name string
		s    schema.Schema
		c    cypher.Config
		want []string
	}{
		{"Enterprise", multiple, cypher.Config{}, nil},
		{"Community", multiple, community, []string{omitted + "2 element(s)"}},
		{"every warning, in the order found", relationships, community, []string{edgeOmitted, omitted + "6 element(s)"}},
		{"a schema that emits nothing", abstract, community, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			elements, warnings := graphTypeOf(t, tc.c, tc.s)
			assert.Equal(t, tc.want, lines(warnings))
			assert.Equal(t, tc.c.Edition == cypher.Community, elements == nil)
		})
	}
}

// Community emits no element, and refuses the schema all the same. One refused property withholds every statement.
func TestGraphType_RefusesATypeNeo4jCannotStore(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source string
		want         []string // each refused "type.property" and why
	}{
		{
			"an optional list of lists",
			"type A {\n id String primary\n m List<List<Integer>>\n}\n",
			[]string{"A.m list element kind List"},
		},
		{
			"a required list of lists",
			"type A {\n id String primary\n m List<List<Integer>> required\n}\n",
			[]string{"A.m list element kind List"},
		},
		{
			"a list of vectors",
			"type A {\n id String primary\n v List<Vector[2]>\n}\n",
			[]string{"A.v list element kind Vector"},
		},
		{
			"a list of a list-typed alias",
			"type Codes = List<String>\ntype A {\n id String primary\n c List<Codes>\n}\n",
			[]string{"A.c list element kind List"},
		},
		{
			"an alias of a list of lists",
			"type Grid = List<List<Float>>\ntype A {\n id String primary\n g Grid\n}\n",
			[]string{"A.g list element kind List"},
		},
		{
			"three levels",
			"type A {\n id String primary\n d List<List<List<String>>>\n}\n",
			[]string{"A.d list element kind List"},
		},
		{
			"two properties of one type, beside a type that holds none",
			"type A {\n id String primary\n m List<List<Integer>>\n v List<Vector[2]>\n}\ntype B {\n id String primary\n n Integer required\n}\n",
			[]string{"A.m list element kind List", "A.v list element kind Vector"},
		},
		{
			"on a part type",
			"type O {\n id String primary\n *-> PS (many) P\n}\npart type P {\n k String primary\n m List<List<Integer>>\n}\n",
			[]string{"P.m list element kind List"},
		},
		{
			"inherited from an abstract type, once for each type that extends it",
			"abstract type Q {\n id String primary\n m List<List<Integer>>\n}\ntype R extends Q {\n n Integer\n}\ntype S extends Q {\n}\n",
			[]string{"R.m list element kind List", "S.m list element kind List"},
		},
		{
			"on an abstract type nothing extends, which has no label",
			"abstract type Q {\n id String primary\n m List<List<Integer>>\n}\ntype R {\n id String primary\n n Integer required\n}\n",
			nil,
		},
		{
			"a vector past the server's limit, beside a type that holds none",
			"type A {\n id String primary\n v Vector[4097]\n}\ntype B {\n id String primary\n n Integer required\n}\n",
			[]string{"A.v vector dimension 4097 exceeds the 4096 that Neo4j stores"},
		},
		{
			"an alias of such a vector",
			"type Wide = Vector[65536]\ntype A {\n id String primary\n v Wide required\n}\n",
			[]string{"A.v vector dimension 65536 exceeds the 4096 that Neo4j stores"},
		},
		{
			"none: a list, the widest vector and scalars",
			"type A {\n id String primary\n tags List<String>\n e Vector[4096]\n n Integer required\n}\n",
			nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := loadString(t, "schema \"le\"\n"+tc.source)
			for _, c := range []cypher.Config{{}, {Edition: cypher.Community}} {
				elements, err := c.GraphType(s)
				var refused []string
				for is := range diagnostictest.Failures(t, err).Issues() {
					require.Equal(t, cypher.E_NEO4J_UNSUPPORTED_TYPE, is.Code())
					refused = append(refused, detail(is, diagnostic.DetailKeyType)+"."+detail(is, diagnostic.DetailKeyProperty)+" "+detail(is, diagnostic.DetailKeyDetail))
				}
				assert.Equal(t, tc.want, refused, "%+v", c)
				assert.Equal(t, tc.want == nil && c.Edition == cypher.Enterprise, len(elements) > 0, "%+v emitted %d elements", c, len(elements))
			}
		})
	}
}

func detail(is diagnostic.Issue, key string) string {
	details := is.Details()
	if i := slices.IndexFunc(details, func(d diagnostic.Detail) bool { return d.Key == key }); i >= 0 {
		return details[i].Value
	}
	return ""
}

// The entry schema names the imported type by its alias, and the text names no Go package.
func TestGraphType_AnUnsupportedElementNamesAnImportedTypeByItsAlias(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"main.yammm": []byte("schema \"main\"\n\nimport \"./grid\" as g\n\ntype A {\n\tid String primary\n\t--> HAS (one) g.A\n}\n"),
		"grid.yammm": []byte("schema \"grid\"\n\ntype A {\n\tid String primary\n\tmatrix List<List<Integer>> required\n}\n"),
	}, "main.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	require.NoError(t, err)
	_, err = cypher.Config{}.GraphType(s)
	issues := slices.Collect(diagnostictest.Failures(t, err).Issues())
	require.Len(t, issues, 1)
	assert.Equal(t, `unsupported type for property "matrix" on type "g.A": list element kind List`, issues[0].Message())
	assert.ElementsMatch(t, []diagnostic.Detail{
		{Key: diagnostic.DetailKeyFormat, Value: "neo4j"},
		{Key: diagnostic.DetailKeyType, Value: "g.A"},
		{Key: diagnostic.DetailKeyProperty, Value: "matrix"},
		{Key: diagnostic.DetailKeyDetail, Value: "list element kind List"},
	}, issues[0].Details())
}

func TestGraphType_WarningsGoToTheCallbackNeverIntoTheError(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		body string
		want error
	}{
		"accepted": {"id String primary", nil},
		"refused":  {"id String primary\n\tnested List<List<String>>", cypher.E_NEO4J_UNSUPPORTED_TYPE},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := loadString(t, "schema \"p\"\n\ntype T {\n\t"+tc.body+"\n\t--> R (_:many) T { x String required }\n}\n\ntype U {\n\tid String primary\n\t--> R (_:many) T\n}\n")
			var got []diagnostic.Code
			elements, err := cypher.Config{}.GraphType(s, cypher.WithWarnings(func(is diagnostic.Issue) { got = append(got, is.Code()) }))
			assert.Equal(t, []diagnostic.Code{cypher.W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED}, got)
			require.ErrorIs(t, err, tc.want)
			assert.Equal(t, tc.want != nil, elements == nil)
			assert.False(t, diagnostictest.Failures(t, err).HasWarnings(), "the error holds a warning")

			for _, opts := range [][]cypher.Option{nil, {cypher.WithWarnings(nil)}} {
				again, err := cypher.Config{}.GraphType(s, opts...)
				require.ErrorIs(t, err, tc.want)
				assert.Equal(t, elements, again)
			}
		})
	}
}
