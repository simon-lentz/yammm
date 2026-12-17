package schema_test

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/expr"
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
	assert.Equal(t, expr.SExpr{expr.Op(">"), expr.SExpr{expr.Op("p"), expr.NewLiteral("total")}, expr.NewLiteral(0.0)}, expr.InvariantExpression(positive))
	assert.Empty(t, named.Documentation())
}
