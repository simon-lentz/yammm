package expr_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/schema"
)

// tree returns the tree of an invariant on a type whose member xs is a list of integers.
func tree(t *testing.T, invariant string) expr.SExpr {
	t.Helper()
	s, err := schema.LoadString(t.Context(), "schema \"s\"\n\ntype T {\n\tid String primary\n\txs List<Integer>\n\t! \"e\" "+invariant+"\n}\n", "s.yammm")
	require.NoError(t, err)
	typ, ok := s.ResolveTypeName("T")
	require.True(t, ok)
	for inv := range typ.Invariants() {
		root, ok := expr.InvariantExpression(inv).(expr.SExpr)
		require.True(t, ok)
		return root
	}
	require.FailNow(t, "T holds no invariant")
	return nil
}

// A call is its function's name, then its receiver, its arguments, its parameters and its body.
func TestSExpr_ReadsACall(t *testing.T) {
	t.Parallel()
	root := tree(t, "xs -> Map |$x| { $x + 1 } == []")
	assert.Equal(t, "==", root.Op())
	call, ok := root.Children()[0].(expr.SExpr)
	require.True(t, ok)
	assert.Equal(t, "Map", call.Op())
	parts := call.Children()
	require.Len(t, parts, 4)

	receiver, ok := parts[0].(expr.SExpr)
	require.True(t, ok)
	assert.Equal(t, "p", receiver.Op())
	name, ok := expr.StringLiteral(receiver.Children()[0])
	assert.True(t, ok)
	assert.Equal(t, "xs", name)
	_, ok = expr.StringLiteral(receiver)
	assert.False(t, ok)
	_, ok = expr.ArgsLiteral(receiver)
	assert.False(t, ok)
	_, ok = expr.ParamsLiteral(receiver)
	assert.False(t, ok)

	args, ok := expr.ArgsLiteral(parts[1])
	assert.True(t, ok)
	assert.Empty(t, args)
	_, ok = expr.ParamsLiteral(parts[1])
	assert.False(t, ok)
	params, ok := expr.ParamsLiteral(parts[2])
	assert.True(t, ok)
	assert.Equal(t, []string{"x"}, params)
	_, ok = expr.ArgsLiteral(parts[2])
	assert.False(t, ok)

	body, ok := parts[3].(expr.SExpr)
	require.True(t, ok)
	assert.Equal(t, "+", body.Op())
	one := body.Children()[1]
	assert.Equal(t, expr.NewLiteral(int64(1)), one)
	_, ok = expr.StringLiteral(one)
	assert.False(t, ok)
}

// The parser leaves an absent body nil, and nil holds no arguments and no parameters.
func TestSExpr_ReadsAnAbsentBodyAsNil(t *testing.T) {
	t.Parallel()
	call, ok := tree(t, "xs -> Sum == 0").Children()[0].(expr.SExpr)
	require.True(t, ok)
	parts := call.Children()
	require.Len(t, parts, 4)
	assert.Nil(t, parts[3])
	_, ok = expr.ArgsLiteral(parts[3])
	assert.False(t, ok)
	_, ok = expr.ParamsLiteral(parts[3])
	assert.False(t, ok)
}

// A holder may write to the operands it reads, and the tree does not change.
func TestSExpr_ChildrenIsACopy(t *testing.T) {
	t.Parallel()
	root := tree(t, "xs == [1]")
	children := root.Children()
	first := children[0]
	children[0] = expr.NewLiteral(nil)
	assert.Equal(t, first, root.Children()[0])
}

func TestSExpr_AnEmptyListHasNoOperand(t *testing.T) {
	t.Parallel()
	list, ok := tree(t, "xs == []").Children()[1].(expr.SExpr)
	require.True(t, ok)
	assert.Equal(t, "[]", list.Op())
	assert.Nil(t, list.Children())
}

func TestNewLiteral_HoldsTheValue(t *testing.T) {
	t.Parallel()
	for _, v := range []any{"s", int64(1), 1.5, true, nil} {
		lit, ok := expr.NewLiteral(v).(*expr.Literal)
		require.True(t, ok)
		assert.Equal(t, v, lit.Val)
	}
}
