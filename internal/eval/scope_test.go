package eval_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/eval"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

// A lambda parameter shadows an outer variable and a member for its body, a bare name included, and the
// outer binding holds again after it.
func TestScope_AParameterShadowsForItsBody(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"xs -> Map |$i| { i } == [3, 1, 2]", "true"},
		{"xs -> Map |$i| { $i } == [3, 1, 2]", "true"},
		{"xs -> All |$self| { $self > 0 }", "true"},
		{"xs -> All |$x| { $self.i == 7 }", "true"},
		{"xs -> All |$x| { xs -> Any |$y| { $y == $x } }", "true"},
		{"[1] -> All { ([2] -> All { $0 == 2 }) && $0 == 1 }", "true"},
		{"[1] -> Reduce(10) |$a, $x| { [2] -> Reduce($a) { $0 + $1 } + $x } == 13", "true"},
	})
}

// PropertyScopeOf binds $self to the members it is given, and copies none of them.
func TestPropertyScopeOf_CopiesNothing(t *testing.T) {
	// AllocsPerRun refuses to run in a parallel test.
	s := yammmtest.Must(schema.LoadString(t.Context(), "schema \"s\"\n\ntype T {\n\tid String primary\n\txs List<Integer>\n\tn1 Integer\n\tn2 Integer\n\tn3 Integer\n\tn4 Integer\n\tn5 Integer\n\tn6 Integer\n\tn7 Integer\n\tn8 Integer\n}\n", "s.yammm"))
	members := func(raw map[string]any) immutable.Properties {
		inst, err := instance.NewValidator(s).ValidateOne(t.Context(), "T", instance.RawInstance{Properties: raw})
		require.NoError(t, err)
		return inst.Properties()
	}
	props := members(map[string]any{"id": "t", "xs": []any{int64(1), int64(2)}})
	scope := eval.PropertyScopeOf(props)

	self, ok := scope.Lookup("self")
	require.True(t, ok)
	viaSelf, ok := self.Any().(immutable.Properties)
	require.True(t, ok)
	xs, _ := viaSelf.Get("xs")
	viaName, _ := scope.Lookup("xs")
	assert.Equal(t, viaName, xs)

	// Wrapping the members again would allocate for each of them.
	many := members(map[string]any{"id": "t", "xs": []any{int64(1)}, "n1": 1, "n2": 2, "n3": 3, "n4": 4, "n5": 5, "n6": 6, "n7": 7, "n8": 8})
	allocs := func(m immutable.Properties) float64 {
		return testing.AllocsPerRun(100, func() { _ = eval.PropertyScopeOf(m) })
	}
	assert.Equal(t, allocs(props), allocs(many))
}
