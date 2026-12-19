package parse

import (
	"errors"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/alecthomas/participle/v2/lexer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/raceskip"
)

func expressionLexer(t *testing.T, ps *parsers, src string) *lexer.PeekingLexer {
	t.Helper()
	lx, err := ps.def.LexString("", src)
	require.NoError(t, err, src)
	plex, err := lexer.Upgrade(lx, ps.elide...)
	require.NoError(t, err, src)
	return plex
}

// whole reports that the text before rest is an expression, with rest what cannot continue it.
func TestSkipExpression_EndsWhereAnExpressionCannotContinue(t *testing.T) {
	t.Parallel()
	ps := mustParsers()
	for _, row := range []struct {
		src, rest string
		whole     bool
	}{
		{"a + b c", "c", true},
		{"a +", "", false},
		{"a ! b", "! b", true},
		{"-!-a.b", "", true},
		{"- ! ( a ) ]", "]", true},
		{") a", ") a", false},
		{"1 2.5", "2.5", true},
		{"$x _", "_", true},
		{"_ X", "X", true},
		{`"s" "t"`, `"t"`, true},
		{"a =~ /b/ c", "c", true},
		{"/b/ c", "c", true},
		{"a in b c", "c", true},
		{"a + in b", "in b", false},
		{"a + part b", "part b", false},
		{"a -> f(b, , ) c", ", ) c", false},
		{"a -> f(, b) c", "b) c", false},
		{"Integer + 1", "Integer + 1", false},
		{"a -> 5", "5", false},
		{"a . 5", "5", false},
		{"a ? b", "b", false},
		{"a ? { b : c } d", "d", true},
		{"a ? { b : c } { d }", "{ d }", true},
		{"a ? { b } c", "} c", false},
		{"a ? { b : c : d }", ": d }", false},
		{"a ? { : c }", ": c }", false},
		{"(a ? { b : c }) d", "d", true},
		{"a -> F (b -> G { c }) d", "d", true},
		{"[a -> F |$x| { $x }] d", "d", true},
		{"a -> F (x) |$a, $b| { $a } (y)", "(y)", true},
		{"a -> F |$a| (x)", "(x)", true},
		{"a -> F |$x, $y,| { $x } b", "b", true},
		{"a -> F |$a b|", "b|", false},
		{"a -> F |x| b", "x| b", false},
		{"a -> F |,| b", ",| b", false},
		{"a -> F { b } { c }", "{ c }", true},
		{"a -> F { b } |$x|", "|$x|", true},
		{"a -> F { b, c }", ", c }", false},
		{"a -> F (x) (y)", "(y)", true},
		{"a -> F |$a| |$b|", "|$b|", true},
		{"a -> F(,) c", "c", true},
		{"a -> F(a,) c", "c", true},
		{"a -> F(a + ,) c", ",) c", false},
		{"a -> F(, b)", "b)", false},
		{"a (b)", "(b)", true},
		{"a { b }", "{ b }", true},
		{"a |$x|", "|$x|", true},
		{"a.b (c)", "(c)", true},
		{"a[0] { b }", "{ b }", true},
		{"a[] b", "] b", false},
		{"a[0, 1] b", ", 1] b", false},
		{"(a) (b)", "(b)", true},
		{"() a", ") a", false},
		{"(a, b)", ", b)", false},
		{"(a b", "b", false},
		{"(a] b", "] b", false},
		{"[a, (b] c", "] c", false},
		{"[a, b c]", "c]", false},
		{"[a, b,] c", "c", true},
		{"[] c", "c", true},
		{"[,] c", ",] c", false},
		{"[a] [b] c", "c", true},
		{"a[0] [1] . b -> c in d e", "e", true},
		{"a -> F -> G(x) -> H |$x| { $x } ! b", "! b", true},
	} {
		end, whole := skipExpression(expressionLexer(t, ps, row.src), ps.tok)
		assert.Equal(t, row.rest, row.src[end:], row.src)
		assert.Equal(t, row.whole, whole, row.src)
	}
}

// Over random token sequences, skipExpression ends at the token the parser stops at when the expression
// parses, and at the token the parser refuses when it does not.
func TestSkipExpression_StopsWhereTheParserStops(t *testing.T) {
	t.Parallel()
	// The draw is read on one goroutine, and the detector multiplies each lex.
	raceskip.Skip(t)
	ps := mustParsers()
	words := []string{
		"a", "b", "B", "Integer", "in", "as", "nil", "true", "1", "2.5", `"s"`, "/r/", "$x", "_",
		"+", "-", "!", "==", "&&", "||", "=~", "(", ")", "[", "]", "{", "}", ",", ":", "?", "->", ".", "|",
	}
	rng := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // a fixed seed makes the sequences reproducible
	parsed, refused := 0, 0
	for range 40_000 {
		parts := make([]string, 1+rng.IntN(12))
		for i := range parts {
			parts[i] = words[rng.IntN(len(words))]
		}
		src := strings.Join(parts, " ")
		lx := expressionLexer(t, ps, src)
		_, _, err := newExprParser(lx, new([]exprDiag), ps.tok).parse(0)
		wantEnd, wantWhole := lx.Peek().Pos.Offset, err == nil
		if err != nil {
			refusal, ok := errors.AsType[*exprError](err)
			require.True(t, ok, "%q: %v", src, err)
			wantEnd = refusal.pos.Offset
			refused++
		} else {
			parsed++
		}
		end, whole := skipExpression(expressionLexer(t, ps, src), ps.tok)
		require.Equal(t, wantEnd, end, src)
		require.Equal(t, wantWhole, whole, src)
	}
	assert.Greater(t, parsed, 1000)
	assert.Greater(t, refused, 1000)
}
