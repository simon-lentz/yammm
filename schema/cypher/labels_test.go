package cypher_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// The label takes the name of the schema that declares the type.
func TestConfig_Label(t *testing.T) {
	t.Parallel()
	place, ok := loadFixture(t, "imports/main").ResolveTypeName("lib.Place")
	require.True(t, ok)
	assert.Equal(t, "lib__Place", cypher.Config{}.Label(place))
	assert.Equal(t, "lib_Place", cypher.Config{LabelSeparator: "_"}.Label(place))
	assert.Equal(t, "app_lib__Place", cypher.Config{LabelPrefix: "app_"}.Label(place))
	assert.Equal(t, "Tenant1_libZPlace", cypher.Config{LabelPrefix: "Tenant1_", LabelSeparator: "Z"}.Label(place))
}

func TestConfig_LabelsYieldsTheClosuresNodeTypes(t *testing.T) {
	t.Parallel()
	sources := map[string][]byte{
		"/virtual/main.yammm": []byte("schema \"main\"\n\nimport \"./geo\" as geo\n\nabstract type Base {\n\tid String primary\n}\n\npart type Note {\n\ttext String\n}\n\ntype Site extends Base {\n\t--> AT (one) geo.Region\n}\n"),
		"/virtual/geo.yammm":  []byte("schema \"geo\"\n\ntype Region {\n\tid String primary\n}\n"),
	}
	s, err := schema.LoadSourcesWithEntry(t.Context(), sources, "/virtual/main.yammm", schema.WithModuleRoot("/virtual"))
	require.NoError(t, err)
	c := cypher.Config{LabelPrefix: "app_"}
	var labels []string
	for ty, label := range c.Labels(s) {
		assert.Equal(t, c.Label(ty), label)
		labels = append(labels, label)
	}
	assert.Equal(t, []string{"app_main__Note", "app_main__Site", "app_geo__Region"}, labels)
	for range c.Labels(s) {
		labels = labels[1:]
		break
	}
	assert.Len(t, labels, 2, "a loop that breaks ends the walk")
}

// maxIdentifier is the bound the package doc states.
const maxIdentifier = 16383

// CheckIdentifiers reports a label setting once for the call and a schema name once per schema. It does not
// judge the name of a schema with no labelled type.
func TestConfig_CheckIdentifiers(t *testing.T) {
	t.Parallel()
	named := func(name string) string {
		return "schema \"" + name + "\"\n\ntype A {\n\tid String primary\n}\n\ntype B {\n\tid String primary\n}\n"
	}
	for _, tt := range []struct {
		name   string
		l      cypher.Config
		src    string
		issues int
		want   string
	}{
		{"a clean schema", cypher.Config{}, named("app"), 0, ""},
		{"the default separator", cypher.Config{}, named("book_catalog"), 0, ""},
		{"a prefix and a separator as configured", cypher.Config{LabelPrefix: "app_", LabelSeparator: "_x_"}, named("book_catalog"), 0, ""},
		{"a name ending in an underscore before a letter separator", cypher.Config{LabelSeparator: "Z"}, named("geo_"), 0, ""},
		{"a separator that starts with a digit", cypher.Config{LabelSeparator: "9"}, named("app"), 0, ""},
		{"a schema name holding the separator", cypher.Config{}, named("a__B"), 1, `schema "a__B" composes no node label`},
		{"a trailing underscore", cypher.Config{}, named("geo_"), 1, `schema "geo_" composes no node label`},
		{"one underscore as the separator", cypher.Config{LabelSeparator: "_"}, named("book_catalog"), 1, `schema "book_catalog" composes no node label`},
		{"a name ending in the separator's start", cypher.Config{LabelSeparator: "_x_"}, named("a_x"), 1, `schema "a_x" composes no node label`},
		{"a letter separator the name holds", cypher.Config{LabelSeparator: "Z"}, named("Zed"), 1, `schema "Zed" composes no node label`},
		{"a separator", cypher.Config{LabelSeparator: "-"}, named("app"), 1, `separator "-" compose no node label: the separator is not`},
		{"a prefix", cypher.Config{LabelPrefix: "9"}, named("app"), 1, `label prefix "9" and separator "__" compose no node label: the prefix is not`},
		{"a setting break is reported alone", cypher.Config{LabelPrefix: "9"}, named("a__B"), 1, `label prefix "9" and separator "__" compose no node label`},
		{"a composed keyword", cypher.Config{LabelSeparator: "S"}, "schema \"A\"\n\ntype C {\n\tid String primary\n}\n", 0, ""},
		{"an abstract type only", cypher.Config{}, "schema \"geo_\"\n\nabstract type A {\n\tid String primary\n}\n", 0, ""},
		{"a schema break is reported once", cypher.Config{LabelSeparator: "T"}, "schema \"STAR\"\n\ntype S {\n\tid String primary\n}\n", 1, `schema "STAR" composes no node label`},
	} {
		issues := slices.Collect(diagnostictest.Failures(t, tt.l.CheckIdentifiers(loadString(t, tt.src))).Issues())
		assert.Len(t, issues, tt.issues, tt.name)
		for _, issue := range issues {
			assert.Equal(t, cypher.E_NEO4J_INVALID_IDENTIFIER, issue.Code(), tt.name)
			assert.Equal(t, diagnostic.Error, issue.Severity(), tt.name)
			assert.Contains(t, issue.Message(), tt.want, tt.name)
		}
	}
}

func TestConfig_CheckJudgesTheClosure(t *testing.T) {
	t.Parallel()
	sources := map[string][]byte{
		"/virtual/main.yammm": []byte("schema \"main_\"\n\nimport \"./geo\" as geo\n\ntype Site {\n\tid String primary\n\t--> AT (one) geo.Region\n}\n"),
		"/virtual/geo.yammm":  []byte("schema \"geo_\"\n\ntype Region {\n\tid String primary\n}\n"),
	}
	s, err := schema.LoadSourcesWithEntry(t.Context(), sources, "/virtual/main.yammm", schema.WithModuleRoot("/virtual"))
	require.NoError(t, err)
	res := diagnostictest.Failures(t, cypher.Config{}.CheckIdentifiers(s))
	assert.Equal(t, 2, res.Len(), "one refusal for each schema")
	assert.Contains(t, res.String(), `schema "geo_"`)
	assert.Contains(t, res.String(), `schema "main_"`)
}

// Each kind of stored name is judged at the bound and one past it, and a key two types declare is reported
// once.
func TestConfig_CheckIdentifiersBoundsEveryStoredName(t *testing.T) {
	t.Parallel()
	long := func(n int) string { return "x" + strings.Repeat("a", n-1) }
	rel := func(n int) string { return strings.Repeat("R", n) }
	label := maxIdentifier - len("s__")
	for _, c := range []struct {
		name, src string
		want      []string
	}{
		{"every name at the bound", "schema \"s\"\n\ntype T" + long(label-1) + " {\n\t" + long(maxIdentifier) + " String primary\n\t--> " + rel(maxIdentifier) + " (one) T" + long(label-1) + "\n}\n", nil},
		{"a label past it", "schema \"s\"\n\ntype T" + long(label) + " {\n\tid String primary\n}\n", []string{"label"}},
		{"a relationship type past it", "schema \"s\"\n\ntype T {\n\tid String primary\n\t--> " + rel(maxIdentifier+1) + " (one) T\n}\n", []string{"relationship type"}},
		{"a property key past it, on two types", "schema \"s\"\n\ntype T {\n\t" + long(maxIdentifier+1) + " String primary\n}\n\ntype U {\n\t" + long(maxIdentifier+1) + " String primary\n}\n", []string{"property key"}},
		{"an edge property key past it", "schema \"s\"\n\ntype T {\n\tid String primary\n\t--> R (one) T {\n\t\t" + long(maxIdentifier+1) + " String\n\t}\n}\n", []string{"property key"}},
	} {
		var got []string
		for issue := range diagnostictest.Failures(t, cypher.Config{}.CheckIdentifiers(loadString(t, c.src))).Issues() {
			assert.Equal(t, cypher.E_NEO4J_INVALID_IDENTIFIER, issue.Code(), c.name)
			assert.Contains(t, issue.Message(), "Neo4j stores at most 16383 characters", c.name)
			assert.False(t, issue.Span().IsZero(), "%s: %s", c.name, issue.Message())
			for _, what := range []string{"label", "relationship type", "property key"} {
				if strings.HasPrefix(issue.Message(), "the "+what+" ") {
					got = append(got, what)
				}
			}
		}
		assert.Equal(t, c.want, got, c.name)
	}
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
		issues := slices.Collect(diagnostictest.Failures(t, want).Issues())
		require.Len(t, issues, 1)
		assert.Equal(t, cypher.E_NEO4J_INVALID_IDENTIFIER, issues[0].Code())
		assert.Equal(t, tc.message, issues[0].Message())
		details := []diagnostic.Detail{{Key: diagnostic.DetailKeyFormat, Value: "neo4j"}, {Key: diagnostic.DetailKeyDetail, Value: tc.reason}}
		if tc.atName != "" {
			details = append(details, diagnostic.Detail{Key: diagnostic.DetailKeySchemaName, Value: tc.atName})
		}
		assert.ElementsMatch(t, details, issues[0].Details())

		elements, err := tc.c.GraphType(s, cypher.WithWarnings(func(is diagnostic.Issue) {
			t.Errorf("GraphType judged on past the refusal: %v", is)
		}))
		assert.Nil(t, elements)
		assert.Equal(t, want, err)
		constraints, err := tc.c.Constraints(s)
		assert.Nil(t, constraints)
		assert.Equal(t, want, err)
		indexes, err := tc.c.Indexes(s)
		assert.Nil(t, indexes)
		assert.Equal(t, want, err)
	}
}
