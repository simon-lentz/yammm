package schema_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/schema"
)

func TestInvariant_AnswersWhatItsSourceStates(t *testing.T) {
	t.Parallel()
	s := loadModel(t)
	invariants := slices.Collect(schemaType(t, s, "Order").AllInvariants())
	require.Len(t, invariants, 2)
	positive, named := invariants[0], invariants[1]
	assert.False(t, positive.IsZero())
	assert.Equal(t, "positive", positive.Name())
	assert.Equal(t, "total > 0.0", positive.Expression())
	assert.Equal(t, "An order costs something.", positive.Documentation())
	assert.Equal(t, `! "positive" total > 0.0`, modelText(t, s, positive.Span()))
	assert.Equal(t, expr.SExpr{expr.Op(">"), expr.SExpr{expr.Op("p"), &expr.Literal{Val: "total"}}, &expr.Literal{Val: 0.0}}, expr.InvariantExpression(positive))
	assert.Empty(t, named.Documentation())
}

func TestExpressionHooks_PanicOnAnotherType(t *testing.T) {
	t.Parallel()
	assert.Panics(t, func() { expr.InvariantExpression(42) })
	assert.Panics(t, func() { expr.PatternRegexp(42) })
	assert.Panics(t, func() { expr.PatternRegexp(schema.EnumConstraint{}) })
}

func TestExpressionReads_LeaveTheExportedSurface(t *testing.T) {
	t.Parallel()
	_, ok := reflect.TypeFor[schema.PatternConstraint]().MethodByName("CompiledPatterns")
	assert.False(t, ok, "schema.PatternConstraint exports CompiledPatterns")
	m, ok := reflect.TypeFor[schema.Invariant]().MethodByName("Expression")
	require.True(t, ok, "schema.Invariant has no Expression method")
	require.Equal(t, 1, m.Type.NumOut())
	assert.Equal(t, reflect.TypeFor[string](), m.Type.Out(0))
}
