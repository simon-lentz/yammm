package cypher_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// loadFixture loads testdata/name.yammm.
func loadFixture(t *testing.T, name string) schema.Schema {
	t.Helper()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)
	s, err := schema.Load(t.Context(), filepath.Join("testdata", name+".yammm"))
	require.NoError(t, err)
	return s
}

func loadString(t *testing.T, src string) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), src, "source.yammm")
	require.NoError(t, err)
	return s
}

// graphTypeOf returns the elements c emits for s and the warnings it draws. A refusal fails t.
func graphTypeOf(t *testing.T, c cypher.Config, s schema.Schema) ([]cypher.Element, []diagnostic.Issue) {
	t.Helper()
	var warnings []diagnostic.Issue
	elements, err := c.GraphType(s, cypher.WithWarnings(func(is diagnostic.Issue) { warnings = append(warnings, is) }))
	require.NoError(t, err)
	return elements, warnings
}

func constraintsOf(t *testing.T, c cypher.Config, s schema.Schema) []cypher.Constraint {
	t.Helper()
	constraints, err := c.Constraints(s)
	require.NoError(t, err)
	return constraints
}

func indexesOf(t *testing.T, c cypher.Config, s schema.Schema) []cypher.Index {
	t.Helper()
	indexes, err := c.Indexes(s)
	require.NoError(t, err)
	return indexes
}

// patterns returns the pattern that the statement of each element on entityType adds.
func patterns(t *testing.T, elements []cypher.Element, entityType string) []string {
	t.Helper()
	var out []string
	for _, e := range elements {
		if e.EntityType == entityType {
			pattern, ok := strings.CutPrefix(e.Statement, "CYPHER 25 ALTER CURRENT GRAPH TYPE ADD { ")
			require.True(t, ok, e.Statement)
			out = append(out, strings.TrimSuffix(pattern, " }"))
		}
	}
	return out
}

// lines renders each issue as "SEVERITY CODE message".
func lines(issues []diagnostic.Issue) []string {
	var out []string
	for _, is := range issues {
		out = append(out, is.Severity().String()+" "+is.Code().String()+" "+is.Message())
	}
	return out
}
