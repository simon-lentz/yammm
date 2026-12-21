package mapping_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/mapping"
	"github.com/simon-lentz/yammm/schema"
)

func TestLabels_Label(t *testing.T) {
	t.Parallel()
	ty, ok := load(t, "schema \"book_catalog\"\n\ntype Publisher {\n\tid String primary\n}\n").Type("Publisher")
	require.True(t, ok)
	for _, tc := range []struct {
		l    mapping.Labels
		want string
	}{
		{mapping.Labels{}, "book_catalog__Publisher"},
		{mapping.Labels{Separator: "_"}, "book_catalog_Publisher"},
		{mapping.Labels{Prefix: "app_"}, "app_book_catalog__Publisher"},
		{mapping.Labels{Prefix: "Tenant1_", Separator: "Z"}, "Tenant1_book_catalogZPublisher"},
	} {
		assert.Equal(t, tc.want, tc.l.Label(ty), "%+v", tc.l)
	}
}

// CheckIdentifiers reports a label setting once for the call and a schema name once per schema. It does not
// judge the name of a schema with no labelled type.
func TestLabels_CheckIdentifiers(t *testing.T) {
	t.Parallel()
	named := func(name string) string {
		return "schema \"" + name + "\"\n\ntype A {\n\tid String primary\n}\n\ntype B {\n\tid String primary\n}\n"
	}
	for _, tt := range []struct {
		name   string
		l      mapping.Labels
		src    string
		issues int
		want   string
	}{
		{"a clean schema", mapping.Labels{}, named("app"), 0, ""},
		{"the default separator", mapping.Labels{}, named("book_catalog"), 0, ""},
		{"a prefix and a separator as configured", mapping.Labels{Prefix: "app_", Separator: "_x_"}, named("book_catalog"), 0, ""},
		{"a name ending in an underscore before a letter separator", mapping.Labels{Separator: "Z"}, named("geo_"), 0, ""},
		{"a separator that starts with a digit", mapping.Labels{Separator: "9"}, named("app"), 0, ""},
		{"a schema name holding the separator", mapping.Labels{}, named("a__B"), 1, `schema "a__B" composes no node label`},
		{"a trailing underscore", mapping.Labels{}, named("geo_"), 1, `schema "geo_" composes no node label`},
		{"one underscore as the separator", mapping.Labels{Separator: "_"}, named("book_catalog"), 1, `schema "book_catalog" composes no node label`},
		{"a name ending in the separator's start", mapping.Labels{Separator: "_x_"}, named("a_x"), 1, `schema "a_x" composes no node label`},
		{"a letter separator the name holds", mapping.Labels{Separator: "Z"}, named("Zed"), 1, `schema "Zed" composes no node label`},
		{"a separator", mapping.Labels{Separator: "-"}, named("app"), 1, `separator "-" compose no node label: the separator is not`},
		{"a prefix", mapping.Labels{Prefix: "9"}, named("app"), 1, `label prefix "9" and separator "__" compose no node label: the prefix is not`},
		{"a setting break is reported alone", mapping.Labels{Prefix: "9"}, named("a__B"), 1, `label prefix "9" and separator "__" compose no node label`},
		{"a composed keyword", mapping.Labels{Separator: "S"}, "schema \"A\"\n\ntype C {\n\tid String primary\n}\n", 0, ""},
		{"an abstract type only", mapping.Labels{}, "schema \"geo_\"\n\nabstract type A {\n\tid String primary\n}\n", 0, ""},
		{"a schema break is reported once", mapping.Labels{Separator: "T"}, "schema \"STAR\"\n\ntype S {\n\tid String primary\n}\n", 1, `schema "STAR" composes no node label`},
	} {
		issues := slices.Collect(diagtest.Failures(t, tt.l.CheckIdentifiers(load(t, tt.src))).Issues())
		assert.Len(t, issues, tt.issues, tt.name)
		for _, issue := range issues {
			assert.Equal(t, mapping.InvalidIdentifier, issue.Code(), tt.name)
			assert.Equal(t, diag.Error, issue.Severity(), tt.name)
			assert.Contains(t, issue.Message(), tt.want, tt.name)
		}
	}
}

func TestLabels_CheckJudgesTheClosure(t *testing.T) {
	t.Parallel()
	sources := map[string][]byte{
		"/virtual/main.yammm": []byte("schema \"main_\"\n\nimport \"./geo\" as geo\n\ntype Site {\n\tid String primary\n\t--> AT (one) geo.Region\n}\n"),
		"/virtual/geo.yammm":  []byte("schema \"geo_\"\n\ntype Region {\n\tid String primary\n}\n"),
	}
	s, err := schema.LoadSourcesWithEntry(t.Context(), sources, "/virtual/main.yammm", schema.WithModuleRoot("/virtual"))
	require.NoError(t, err)
	res := diagtest.Failures(t, mapping.Labels{}.CheckIdentifiers(s))
	assert.Equal(t, 2, res.Len(), "one refusal for each schema")
	assert.Contains(t, res.String(), `schema "geo_"`)
	assert.Contains(t, res.String(), `schema "main_"`)
}

// Each kind of stored name is judged at the bound and one past it, and a key two types declare is reported
// once.
func TestLabels_CheckIdentifiersBoundsEveryStoredName(t *testing.T) {
	t.Parallel()
	long := func(n int) string { return "x" + strings.Repeat("a", n-1) }
	rel := func(n int) string { return strings.Repeat("R", n) }
	label := mapping.MaxIdentifier - len("s__")
	for _, c := range []struct {
		name, src string
		want      []string
	}{
		{"every name at the bound", "schema \"s\"\n\ntype T" + long(label-1) + " {\n\t" + long(mapping.MaxIdentifier) + " String primary\n\t--> " + rel(mapping.MaxIdentifier) + " (one) T" + long(label-1) + "\n}\n", nil},
		{"a label past it", "schema \"s\"\n\ntype T" + long(label) + " {\n\tid String primary\n}\n", []string{"label"}},
		{"a relationship type past it", "schema \"s\"\n\ntype T {\n\tid String primary\n\t--> " + rel(mapping.MaxIdentifier+1) + " (one) T\n}\n", []string{"relationship type"}},
		{"a property key past it, on two types", "schema \"s\"\n\ntype T {\n\t" + long(mapping.MaxIdentifier+1) + " String primary\n}\n\ntype U {\n\t" + long(mapping.MaxIdentifier+1) + " String primary\n}\n", []string{"property key"}},
		{"an edge property key past it", "schema \"s\"\n\ntype T {\n\tid String primary\n\t--> R (one) T {\n\t\t" + long(mapping.MaxIdentifier+1) + " String\n\t}\n}\n", []string{"property key"}},
	} {
		var got []string
		for issue := range diagtest.Failures(t, mapping.Labels{}.CheckIdentifiers(load(t, c.src))).Issues() {
			assert.Equal(t, mapping.InvalidIdentifier, issue.Code(), c.name)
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
