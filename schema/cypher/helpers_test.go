package cypher_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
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

// constraintsOf returns the constraints c emits for s and the warnings it draws. A refusal fails t.
func constraintsOf(t *testing.T, c cypher.Config, s schema.Schema) ([]cypher.Constraint, []diag.Issue) {
	t.Helper()
	var warnings []diag.Issue
	constraints, err := c.Constraints(s, cypher.WithWarnings(func(is diag.Issue) { warnings = append(warnings, is) }))
	require.NoError(t, err)
	return constraints, warnings
}

func indexesOf(t *testing.T, c cypher.Config, s schema.Schema) []cypher.Index {
	t.Helper()
	indexes, err := c.Indexes(s)
	require.NoError(t, err)
	return indexes
}

func onRelationship(c cypher.Constraint) bool {
	return c.Kind == cypher.ConstraintRelationshipNotNull || c.Kind == cypher.ConstraintRelationshipType
}

// requirements returns what follows REQUIRE in the statement of each node constraint.
func requirements(constraints []cypher.Constraint) []string {
	var out []string
	for _, c := range constraints {
		if !onRelationship(c) {
			_, require, _ := strings.Cut(c.Statement, "REQUIRE ")
			out = append(out, require)
		}
	}
	return out
}

func relationshipStatements(constraints []cypher.Constraint) []string {
	var out []string
	for _, c := range constraints {
		if onRelationship(c) {
			out = append(out, c.Statement)
		}
	}
	return out
}

// lines renders each issue as "SEVERITY CODE message".
func lines(issues []diag.Issue) []string {
	var out []string
	for _, is := range issues {
		out = append(out, is.Severity().String()+" "+is.Code().String()+" "+is.Message())
	}
	return out
}
