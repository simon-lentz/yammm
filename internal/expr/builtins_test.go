package expr_test

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/expr"
)

// catalogue returns the spec of each builtin testdata/builtin_names.txt names.
func catalogue(t *testing.T) []expr.BuiltinSpec {
	t.Helper()
	data, err := os.ReadFile("testdata/builtin_names.txt")
	require.NoError(t, err)
	var specs []expr.BuiltinSpec
	for name := range strings.FieldsSeq(string(data)) {
		s, ok := expr.LookupBuiltin(name)
		require.True(t, ok, name)
		specs = append(specs, s)
	}
	return specs
}

func TestLookupBuiltin_ReadsTheExactName(t *testing.T) {
	t.Parallel()
	s, ok := expr.LookupBuiltin("Len")
	require.True(t, ok)
	assert.Equal(t, "Len", s.Name)
	for _, name := range []string{"len", "LEN", "lEN", "Bogus", ""} {
		_, ok := expr.LookupBuiltin(name)
		assert.False(t, ok, name)
	}
}

func TestLookupBuiltin_ArgsDoNotAliasTheCatalogue(t *testing.T) {
	t.Parallel()
	first, ok := expr.LookupBuiltin("Substring")
	require.True(t, ok)
	require.NotEmpty(t, first.Args)
	want := first.Args[0]
	first.Args[0] = expr.ArgPattern
	require.NotEqual(t, want, first.Args[0])

	second, ok := expr.LookupBuiltin("Substring")
	require.True(t, ok)
	assert.Equal(t, want, second.Args[0])
}

func TestBuiltins_FieldsAgree(t *testing.T) {
	t.Parallel()
	for _, s := range catalogue(t) {
		if s.Params == expr.BindNone {
			assert.Zero(t, s.MaxParams, "%s binds no parameter", s.Name)
		} else {
			assert.True(t, s.AcceptBody && s.MaxParams > 0, "%s binds a parameter, so it takes a body and a parameter", s.Name)
		}
		if s.Params == expr.BindAccumulatorElement {
			assert.Equal(t, 2, s.MaxParams, "%s binds an accumulator and an element", s.Name)
		}
		elementOfReceiver := s.Params == expr.BindElement || s.Params == expr.BindAccumulatorElement ||
			s.Result == expr.ResultElement || s.Result == expr.ResultFlattened
		takesList := s.Receiver == expr.RecvList || s.Receiver == expr.RecvSeededList || s.Receiver == expr.RecvOrderedList ||
			s.Receiver == expr.RecvStringList || s.Receiver == expr.RecvNumericList
		if elementOfReceiver {
			assert.True(t, takesList, "%s binds or yields an element of its receiver, so it takes a list", s.Name)
		}
		switch {
		case s.MaxArgs == 0:
			assert.Empty(t, s.Args, "%s takes no argument", s.Name)
		case s.MaxArgs > 0:
			assert.Len(t, s.Args, s.MaxArgs, "%s states a kind for each argument", s.Name)
		default:
			assert.NotEmpty(t, s.Args, "%s takes unbounded arguments, so it states the kind that repeats", s.Name)
		}
	}
	lest, ok := expr.LookupBuiltin("Lest")
	require.True(t, ok)
	assert.True(t, lest.AcceptBody && lest.Params == expr.BindNone && lest.MaxParams == 0,
		"Lest evaluates its body in the caller's scope: %+v", lest)
}

// The last argument kind repeats past the end, and a builtin with no argument states none.
func TestBuiltinSpec_ArgAt(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		at   int
		want expr.ArgKind
		ok   bool
	}{
		{"Substring", 0, expr.ArgInteger, true},
		{"Substring", 1, expr.ArgInteger, true},
		{"Replace", 2, expr.ArgString, true},
		{"Coalesce", 7, expr.ArgAny, true},
		{"Upper", 0, expr.ArgAny, false},
	} {
		s, ok := expr.LookupBuiltin(tc.name)
		require.True(t, ok)
		got, ok := s.ArgAt(tc.at)
		assert.Equal(t, tc.ok, ok, "%s at %d", tc.name, tc.at)
		assert.Equal(t, tc.want, got, "%s at %d", tc.name, tc.at)
	}
}

// A diagnostic names an argument's kind with its article.
func TestArgKind_String(t *testing.T) {
	t.Parallel()
	for kind, want := range map[expr.ArgKind]string{
		expr.ArgAny:           "any value",
		expr.ArgString:        "a string",
		expr.ArgNumber:        "a number",
		expr.ArgInteger:       "an integer",
		expr.ArgBoolean:       "a boolean",
		expr.ArgPattern:       "a pattern literal",
		expr.ArgOrdered:       "a value the total order ranks",
		expr.ArgOrderedScalar: "a scalar the total order ranks",
	} {
		assert.Equal(t, want, kind.String())
	}
}

// Min and Max with an argument take a scalar, since the order would rank a list above every scalar.
func TestBuiltins_BodyAndScalarKinds(t *testing.T) {
	t.Parallel()
	predicates := []string{"Filter", "Count", "All", "Any", "AllOrNone"}
	for _, s := range catalogue(t) {
		want := expr.ArgAny
		if slices.Contains(predicates, s.Name) {
			want = expr.ArgBoolean
		}
		assert.Equal(t, want, s.Body, "%s's body", s.Name)
		if s.Body != expr.ArgAny {
			assert.True(t, s.AcceptBody, "%s states a body kind, so it takes a body", s.Name)
		}
	}
	for _, name := range []string{"Min", "Max"} {
		s, ok := expr.LookupBuiltin(name)
		require.True(t, ok)
		k, ok := s.ArgAt(0)
		assert.True(t, ok, name)
		assert.Equal(t, expr.ArgOrderedScalar, k, name)
	}
	then, ok := expr.LookupBuiltin("Then")
	require.True(t, ok)
	assert.True(t, then.Result == expr.ResultPresentBody && then.Params == expr.BindPresentReceiver,
		"Then runs its body on a present receiver alone: %+v", then)
}
