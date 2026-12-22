package cypher_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// A kind outside the enum names no remote type, and no edition holds it.
func TestConstraintKind_NamesItsRemoteTypeEntityAndEdition(t *testing.T) {
	t.Parallel()
	type row struct {
		remoteType              string
		onRelationship          bool
		enterprise, onCommunity bool
	}
	named := map[cypher.ConstraintKind]row{
		cypher.ConstraintUnique:              {"UNIQUENESS", false, true, true},
		cypher.ConstraintNotNull:             {"NODE_PROPERTY_EXISTENCE", false, true, false},
		cypher.ConstraintType:                {"NODE_PROPERTY_TYPE", false, true, false},
		cypher.ConstraintNodeKey:             {"NODE_KEY", false, true, false},
		cypher.ConstraintRelationshipNotNull: {"RELATIONSHIP_PROPERTY_EXISTENCE", true, true, false},
		cypher.ConstraintRelationshipType:    {"RELATIONSHIP_PROPERTY_TYPE", true, true, false},
	}
	for i := -64; i < 64; i++ {
		k := cypher.ConstraintKind(i)
		want, ok := named[k]
		if !ok {
			want = row{remoteType: "ConstraintKind(" + strconv.Itoa(i) + ")"}
		}
		assert.Equal(t, want, row{k.String(), k.OnRelationship(), cypher.Enterprise.CanHold(k), cypher.Community.CanHold(k)})
		assert.False(t, cypher.Edition(9).CanHold(k), "a value that names no edition holds %v", k)
	}
}

// The abstract_types and inheritance goldens hold no statement for their abstract types. In the collision
// fixture two pairs of constraints join to one readable name, and the server would skip the second of each.
func TestConstraints_Golden(t *testing.T) {
	t.Parallel()
	for _, fixture := range []string{
		"abstract_types", "aliases", "basic", "composite_pk", "constraints_collision", "enum_pattern",
		"inheritance", "list_properties", "multiple_types", "part_types", "relationships",
	} {
		t.Run(fixture, func(t *testing.T) {
			t.Parallel()
			constraints, _ := constraintsOf(t, cypher.Config{}, loadFixture(t, fixture))
			seen := make(map[string]bool)
			for _, c := range constraints {
				assert.False(t, seen[c.Name], "two constraints share the name %s", c.Name)
				seen[c.Name] = true
				assert.True(t, strings.HasPrefix(c.Statement, "CREATE CONSTRAINT `"+c.Name+"` IF NOT EXISTS "), c.Statement)
			}
			yammmtest.GoldenJSON(t, "constraints_"+strings.TrimPrefix(fixture, "constraints_"), constraints)
		})
	}
}

// A schema's construction is where map iteration could decide an order, so each run loads the source again.
func TestConstraints_DeterministicAcrossLoads(t *testing.T) {
	t.Parallel()
	for _, fixture := range []string{"constraints_collision", "multiple_types", "relationships"} {
		first, _ := constraintsOf(t, cypher.Config{}, loadFixture(t, fixture))
		for range 5 {
			next, _ := constraintsOf(t, cypher.Config{}, loadFixture(t, fixture))
			assert.Equal(t, first, next)
		}
	}
}

func TestConstraints_TheConfigSelectsTheKinds(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, fixture string
		c             cypher.Config
		want          []string
	}{
		{
			"a NODE KEY replaces its key's UNIQUE and NOT NULL", "basic",
			cypher.Config{NodeKeys: true, TypeConstraints: cypher.NoProperties},
			[]string{"n.`id` IS NODE KEY", "n.`name` IS NOT NULL", "n.`count` IS NOT NULL", "n.`active` IS NOT NULL", "n.`created_at` IS NOT NULL"},
		},
		{
			"a composite NODE KEY", "composite_pk",
			cypher.Config{NodeKeys: true, TypeConstraints: cypher.NoProperties},
			[]string{"(n.`schema_id`, n.`record_id`) IS NODE KEY", "n.`name` IS NOT NULL"},
		},
		{
			"a part is keyed on its composed path, and its declared key keeps its NOT NULL", "part_types",
			cypher.Config{NodeKeys: true, TypeConstraints: cypher.NoProperties},
			[]string{
				"n.`_composed_key` IS UNIQUE", "n.`_composed_key` IS NOT NULL",
				"n.`line_id` IS NOT NULL", "n.`description` IS NOT NULL", "n.`quantity` IS NOT NULL",
				"n.`order_id` IS NODE KEY", "n.`customer` IS NOT NULL",
			},
		},
		{
			"required properties alone get a type", "basic",
			cypher.Config{TypeConstraints: cypher.RequiredProperties},
			[]string{
				"n.`id` IS UNIQUE",
				"n.`id` IS NOT NULL", "n.`name` IS NOT NULL", "n.`count` IS NOT NULL", "n.`active` IS NOT NULL", "n.`created_at` IS NOT NULL",
				"n.`id` IS :: STRING", "n.`name` IS :: STRING", "n.`count` IS :: INTEGER", "n.`active` IS :: BOOLEAN", "n.`created_at` IS :: ZONED DATETIME",
			},
		},
		{
			"a required list gets a type and an optional one does not", "list_properties",
			cypher.Config{TypeConstraints: cypher.RequiredProperties},
			[]string{
				"n.`id` IS UNIQUE",
				"n.`id` IS NOT NULL", "n.`name` IS NOT NULL", "n.`active` IS NOT NULL", "n.`labels` IS NOT NULL", "n.`embed` IS NOT NULL",
				"n.`labels` IS :: LIST<STRING NOT NULL>",
				"n.`id` IS :: STRING", "n.`name` IS :: STRING", "n.`active` IS :: BOOLEAN", "n.`embed` IS :: LIST<FLOAT NOT NULL>",
			},
		},
		{
			"no type for a list", "list_properties",
			cypher.Config{TypeConstraints: cypher.NoProperties},
			[]string{
				"n.`id` IS UNIQUE",
				"n.`id` IS NOT NULL", "n.`name` IS NOT NULL", "n.`active` IS NOT NULL", "n.`labels` IS NOT NULL", "n.`embed` IS NOT NULL",
			},
		},
		{"Community holds UNIQUE alone", "basic", cypher.Config{Edition: cypher.Community}, []string{"n.`id` IS UNIQUE"}},
		{"Community takes UNIQUE for a NODE KEY", "basic", cypher.Config{NodeKeys: true, Edition: cypher.Community}, []string{"n.`id` IS UNIQUE"}},
		{"and for a composite one", "composite_pk", cypher.Config{NodeKeys: true, Edition: cypher.Community}, []string{"(n.`schema_id`, n.`record_id`) IS UNIQUE"}},
		{"and for each type's", "multiple_types", cypher.Config{NodeKeys: true, Edition: cypher.Community}, []string{"n.`id` IS UNIQUE", "(n.`uid`, n.`sku`) IS UNIQUE"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			constraints, _ := constraintsOf(t, tc.c, loadFixture(t, tc.fixture))
			assert.Equal(t, tc.want, requirements(constraints))
		})
	}
}

const (
	nodeKeyWarning = "warning W_NEO4J_NODE_KEY_UNSUPPORTED NODE KEY constraints require Neo4j Enterprise; emitting UNIQUE for primary keys instead"
	omittedWarning = "warning W_NEO4J_EDITION_CONSTRAINT_OMITTED the target Neo4j edition cannot hold "
)

// Under Community the count with NODE KEY on equals the count with it off, so a key whose NODE KEY degrades
// keeps its NOT NULL.
func TestConstraints_WarnsOncePerCallOfWhatTheEditionCannotHold(t *testing.T) {
	t.Parallel()
	abstract := loadString(t, "schema \"empty\"\n\nabstract type Base {\n\tid String primary\n}\n")
	multiple, relationships := loadFixture(t, "multiple_types"), loadFixture(t, "relationships")
	const (
		multipleOmitted     = omittedWarning + "10 of 12 constraints; omitting 4 NOT NULL, 6 PROPERTY_TYPE"
		relationshipOmitted = omittedWarning + "13 of 17 constraints; omitting 4 NOT NULL, 4 PROPERTY_TYPE, 2 relationship NOT NULL, 3 relationship PROPERTY_TYPE"
		edgeOmitted         = `warning W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED edge property "title" of relationship type "EMPLOYS" is required in one declaration, and the relation EMPLOYS declared on type "Company" holds it optional; one relationship type holds one NOT NULL for every edge, so its NOT NULL is omitted`
	)
	for _, tc := range []struct {
		name string
		s    schema.Schema
		c    cypher.Config
		want []string
	}{
		{"Enterprise", multiple, cypher.Config{}, nil},
		{"Enterprise and NODE KEY", multiple, cypher.Config{NodeKeys: true}, nil},
		{"Community", multiple, cypher.Config{Edition: cypher.Community}, []string{multipleOmitted}},
		{"Community and NODE KEY", multiple, cypher.Config{Edition: cypher.Community, NodeKeys: true}, []string{nodeKeyWarning, multipleOmitted}},
		{"every warning, in the order found", relationships, cypher.Config{Edition: cypher.Community, NodeKeys: true}, []string{nodeKeyWarning, edgeOmitted, relationshipOmitted}},
		{"a schema that emits nothing", abstract, cypher.Config{Edition: cypher.Community}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// A map-ordered count would differ between calls.
			for range 20 {
				_, warnings := constraintsOf(t, tc.c, tc.s)
				require.Equal(t, tc.want, lines(warnings))
			}
		})
	}
}

// Neo4j has no nested collection property type, and a setting decides only what is emitted for a schema the
// generator accepts. One refused property withholds every statement.
func TestConstraints_ANestedCollectionIsRefusedUnderEverySetting(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source string
		want         []string // each refused "type.property" and the element kind named
	}{
		{
			"an optional list of lists",
			"type A {\n id String primary\n m List<List<Integer>>\n}\n",
			[]string{"A.m List"},
		},
		{
			"a required list of lists",
			"type A {\n id String primary\n m List<List<Integer>> required\n}\n",
			[]string{"A.m List"},
		},
		{
			"a list of vectors",
			"type A {\n id String primary\n v List<Vector[2]>\n}\n",
			[]string{"A.v Vector"},
		},
		{
			"a list of a list-typed alias",
			"type Codes = List<String>\ntype A {\n id String primary\n c List<Codes>\n}\n",
			[]string{"A.c List"},
		},
		{
			"an alias of a list of lists",
			"type Grid = List<List<Float>>\ntype A {\n id String primary\n g Grid\n}\n",
			[]string{"A.g List"},
		},
		{
			"three levels",
			"type A {\n id String primary\n d List<List<List<String>>>\n}\n",
			[]string{"A.d List"},
		},
		{
			"two properties of one type, beside a type that holds none",
			"type A {\n id String primary\n m List<List<Integer>>\n v List<Vector[2]>\n}\ntype B {\n id String primary\n n Integer required\n}\n",
			[]string{"A.m List", "A.v Vector"},
		},
		{
			"on a part type",
			"type O {\n id String primary\n *-> PS (many) P\n}\npart type P {\n k String primary\n m List<List<Integer>>\n}\n",
			[]string{"P.m List"},
		},
		{
			"inherited from an abstract type, once for each type that extends it",
			"abstract type Q {\n id String primary\n m List<List<Integer>>\n}\ntype R extends Q {\n n Integer\n}\ntype S extends Q {\n}\n",
			[]string{"R.m List", "S.m List"},
		},
		{
			"on an abstract type nothing extends, which has no label",
			"abstract type Q {\n id String primary\n m List<List<Integer>>\n}\ntype R {\n id String primary\n n Integer required\n}\n",
			nil,
		},
		{
			"no nested collection: a list, a vector and scalars",
			"type A {\n id String primary\n tags List<String>\n e Vector[3]\n n Integer required\n}\n",
			nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := loadString(t, "schema \"le\"\n"+tc.source)
			for _, c := range []cypher.Config{
				{},
				{TypeConstraints: cypher.RequiredProperties},
				{TypeConstraints: cypher.NoProperties},
				{Edition: cypher.Community},
				{Edition: cypher.Community, TypeConstraints: cypher.NoProperties},
				{NodeKeys: true, TypeConstraints: cypher.NoProperties},
			} {
				constraints, err := c.Constraints(s)
				var refused []string
				for is := range diagnostictest.Failures(t, err).Issues() {
					require.Equal(t, cypher.E_NEO4J_UNSUPPORTED_TYPE, is.Code())
					kind, ok := strings.CutPrefix(detail(is, diagnostic.DetailKeyDetail), "list element kind ")
					assert.True(t, ok, is.Message())
					refused = append(refused, detail(is, diagnostic.DetailKeyType)+"."+detail(is, diagnostic.DetailKeyProperty)+" "+kind)
				}
				assert.Equal(t, tc.want, refused, "%+v", c)
				assert.Equal(t, tc.want == nil, len(constraints) > 0, "%+v emitted %d constraints", c, len(constraints))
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
func TestConstraints_AnUnsupportedElementNamesAnImportedTypeByItsAlias(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"main.yammm": []byte("schema \"main\"\n\nimport \"./grid\" as g\n\ntype A {\n\tid String primary\n\t--> HAS (one) g.A\n}\n"),
		"grid.yammm": []byte("schema \"grid\"\n\ntype A {\n\tid String primary\n\tmatrix List<List<Integer>> required\n}\n"),
	}, "main.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	require.NoError(t, err)
	_, err = cypher.Config{}.Constraints(s)
	issues := slices.Collect(diagnostictest.Failures(t, err).Issues())
	require.Len(t, issues, 1)
	assert.Equal(t, `unsupported list element type for property "matrix" on type "g.A": list element kind List`, issues[0].Message())
	assert.ElementsMatch(t, []diagnostic.Detail{
		{Key: diagnostic.DetailKeyFormat, Value: "neo4j"},
		{Key: diagnostic.DetailKeyType, Value: "g.A"},
		{Key: diagnostic.DetailKeyProperty, Value: "matrix"},
		{Key: diagnostic.DetailKeyDetail, Value: "list element kind List"},
	}, issues[0].Details())
}

func TestConstraints_TheEntrySchemasTypesComeBeforeAnImports(t *testing.T) {
	t.Parallel()
	constraints, _ := constraintsOf(t, cypher.Config{TypeConstraints: cypher.NoProperties}, loadFixture(t, "imports/main"))
	var labels []string
	for _, c := range constraints {
		if c.Kind == cypher.ConstraintUnique {
			labels = append(labels, c.LabelOrType)
		}
	}
	assert.Equal(t, []string{"main__Person", "main__Company", "lib__Place"}, labels)
}

// Neo4j 5.26 stops the database on a create whose name is 8,150 bytes or more, so a long derived name is cut
// to a digest-suffixed one that fits, and a name that fits is kept.
func TestDerivedNames_ALongNameIsCutToFit(t *testing.T) {
	t.Parallel()
	const bound = 8000
	for _, n := range []int{bound - 100, 12000} {
		prop := "p" + strings.Repeat("a", n)
		s := loadString(t, "schema \"s\"\n\ntype T {\n\t"+prop+" String primary\n\tq String @index\n\t@@index(q, "+prop+")\n}\n")
		var names []string
		for _, idx := range indexesOf(t, cypher.Config{}, s) {
			names = append(names, idx.Name)
		}
		constraints, _ := constraintsOf(t, cypher.Config{}, s)
		for _, c := range constraints {
			names = append(names, c.Name)
		}
		longest := 0
		for _, name := range names {
			longest = max(longest, len(name))
		}
		assert.LessOrEqual(t, longest, bound)
		assert.Greater(t, longest, bound-200, "no name reaches the bound")
	}
}

func TestConstraints_WarningsGoToTheCallbackNeverIntoTheError(t *testing.T) {
	t.Parallel()
	c := cypher.Config{Edition: cypher.Community, NodeKeys: true}
	for name, tc := range map[string]struct {
		body string
		want error
	}{
		"accepted": {"id String primary", nil},
		"refused":  {"id String primary\n\tnested List<List<String>>", cypher.E_NEO4J_UNSUPPORTED_TYPE},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := loadString(t, "schema \"p\"\n\ntype T {\n\t"+tc.body+"\n}\n")
			var got []diagnostic.Code
			constraints, err := c.Constraints(s, cypher.WithWarnings(func(is diagnostic.Issue) { got = append(got, is.Code()) }))
			assert.Equal(t, []diagnostic.Code{cypher.W_NEO4J_NODE_KEY_UNSUPPORTED, cypher.W_NEO4J_EDITION_CONSTRAINT_OMITTED}, got)
			require.ErrorIs(t, err, tc.want)
			assert.Equal(t, tc.want != nil, constraints == nil)
			assert.False(t, diagnostictest.Failures(t, err).HasWarnings(), "the error holds a warning")

			for _, opts := range [][]cypher.Option{nil, {cypher.WithWarnings(nil)}} {
				again, err := c.Constraints(s, opts...)
				require.ErrorIs(t, err, tc.want)
				assert.Equal(t, constraints, again)
			}
		})
	}
}

// The digest reads a key's properties sorted, so the order a key is declared in never renames a deployed
// constraint.
func TestConstraints_ADigestIgnoresTheKeysOrder(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"b String primary\n\ta String primary", "a String primary\n\tb String primary"} {
		s := loadString(t, "schema \"n\"\n\ntype T {\n\t"+key+"\n}\n\ntype T_b { a String primary }\n\ntype T_a { b String primary }\n")
		constraints, _ := constraintsOf(t, cypher.Config{Edition: cypher.Community}, s)
		var names []string
		for _, c := range constraints {
			names = append(names, c.Name)
		}
		_, digest, _ := strings.Cut(names[0], "_unique_")
		assert.Equal(t, "087c94", digest, "%v", names)
	}
}
