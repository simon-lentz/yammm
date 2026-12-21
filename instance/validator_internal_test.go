package instance

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/eval"
	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// The load refuses these expressions, so no instance can read one through the public calls. These tests give
// each to the evaluator over the scope the validator builds.

// judged is one expression, the issues its load draws, and its evaluation on each scope.
type judged struct {
	source  string
	issues  []diagnostic.Issue
	answers []answer
}

type answer struct {
	holds bool
	err   error
}

func (j judged) refused() bool { return len(j.issues) > 0 }

// orderText returns testdata/schemas/order.yammm with invariants added to Order, its last type. Each is named
// by its index, which every issue about it quotes.
func orderText(tb testing.TB, invariants []string) string {
	tb.Helper()
	text, found := strings.CutSuffix(string(yammmtest.Must(os.ReadFile("testdata/schemas/order.yammm"))), "}\n")
	require.True(tb, found)
	var src strings.Builder
	src.WriteString(text)
	for i, invariant := range invariants {
		fmt.Fprintf(&src, "\t! \"e%d\" %s\n", i, invariant)
	}
	src.WriteString("}\n")
	return src.String()
}

// judgeAll judges every source by the load and by its evaluation over each scope. A batch's issues stay under
// the load's issue limit.
func judgeAll(tb testing.TB, sources []string, scopes ...*eval.Scope) []judged {
	tb.Helper()
	var out []judged
	for batch := range slices.Chunk(sources, 20) {
		out = append(out, judgeBatch(tb, batch, scopes)...)
	}
	return out
}

func judgeBatch(tb testing.TB, sources []string, scopes []*eval.Scope) []judged {
	tb.Helper()
	text := orderText(tb, sources)
	_, res := diagnostictest.Capture(tb, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadString(tb.Context(), text, "s.yammm", schema.WithWarnings(warn))
	})
	require.False(tb, res.LimitReached())
	out := make([]judged, len(sources))
	for issue := range res.Issues() {
		_, rest, _ := strings.Cut(issue.Message(), `invariant "e`)
		index, _, _ := strings.Cut(rest, `"`)
		i, err := strconv.Atoi(index)
		require.NoError(tb, err, "an issue names no expression: %s", issue.Message())
		out[i].issues = append(out[i].issues, issue)
	}

	file, issues := parse.Parse([]byte(text), yammmtest.Must(location.NewSourceID("s.yammm")))
	require.Empty(tb, issues)
	order := file.Types[slices.IndexFunc(file.Types, func(ty *parse.TypeDecl) bool { return ty.Name == "Order" })]
	require.Len(tb, order.Invariants, len(sources))
	evaluator := eval.NewEvaluator()
	for i, invariant := range order.Invariants {
		out[i].source = sources[i]
		for _, scope := range scopes {
			out[i].answers = append(out[i].answers, evaluate(tb, evaluator, invariant.Expr, scope))
		}
	}
	return out
}

// evaluate reads a panic as an error: the evaluator takes only trees the load accepts.
func evaluate(tb testing.TB, evaluator *eval.Evaluator, tree expr.Expression, scope *eval.Scope) (a answer) {
	tb.Helper()
	defer func() {
		if r := recover(); r != nil {
			a = answer{err: fmt.Errorf("panic: %v", r)}
		}
	}()
	holds, err := evaluator.EvaluateBool(tb.Context(), tree, scope)
	return answer{holds, err}
}

// orderScope returns the scope of testdata/schemas/order.json with over's members in place of its own.
func orderScope(tb testing.TB, over map[string]any) *eval.Scope {
	tb.Helper()
	var props map[string]any
	decoder := json.NewDecoder(strings.NewReader(string(yammmtest.Must(os.ReadFile("testdata/schemas/order.json")))))
	decoder.UseNumber()
	require.NoError(tb, decoder.Decode(&props))
	maps.Copy(props, over)
	v := NewValidator(yammmtest.Must(schema.LoadString(tb.Context(), orderText(tb, nil), "s.yammm")))
	inst, err := v.ValidateOne(tb.Context(), "Order", RawInstance{Properties: props})
	require.NoError(tb, err)
	return eval.PropertyScopeOf(v.scopeOf(inst))
}

func scopeOfProperties(props map[string]any) *eval.Scope {
	return eval.PropertyScopeOf(immutable.WrapProperties(props))
}

const (
	answersFalse = "the evaluator answers false"
	// holds marks an expression that holds without reading the instance, so it holds on an empty one too.
	holds = "the evaluator holds"

	// unevaluable marks a row whose evaluation is not checked: the evaluator is not built for its tree.
	unevaluable = "the evaluator takes no such tree"

	strayPattern = "a pattern literal stands only on the right of =~ or !~ and as the argument of Match"
)

func TestEvaluator_HonorsNothingTheLoadRefuses(t *testing.T) {
	t.Parallel()
	rows := []struct {
		invariant string
		code      diagnostic.Code
		want      string // a fragment of the load's message
		evaluator string // a fragment of the evaluation's error, or answersFalse or holds
	}{
		{`CUSTOMERS -> All |$c| { $c.name != "" }`, schema.E_INVALID_INVARIANT, "association", "which has no members"},
		{`PLACED_BY.name != ""`, schema.E_INVALID_INVARIANT, "association", "which has no members"},
		{`CUSTOMERS -> First.name != ""`, schema.E_INVALID_INVARIANT, "association", "which has no members"},
		{`LINES -> All |$l| { $l.qnty > 0 }`, schema.E_UNKNOWN_PROPERTY, "qnty", answersFalse},
		{`LINES -> All { $0.qnty > 0 }`, schema.E_UNKNOWN_PROPERTY, "qnty", answersFalse},
		{`LINES[0].qnty > 0`, schema.E_UNKNOWN_PROPERTY, "qnty", answersFalse},
		{`MAIN_LINE.qnty > 0`, schema.E_UNKNOWN_PROPERTY, "qnty", answersFalse},
		{`LINES -> First.qnty > 0`, schema.E_UNKNOWN_PROPERTY, "qnty", answersFalse},
		{`$self.nonexistent != ""`, schema.E_UNKNOWN_PROPERTY, "nonexistent", holds},
		{`nonexistent != ""`, schema.E_UNKNOWN_PROPERTY, "nonexistent", holds},
		{`LINES -> Map |$l| { $l.ITEM } -> All |$x| { $x.qty > 0 }`, schema.E_UNKNOWN_PROPERTY, "qty", answersFalse},
		{`name -> Slice(nonexistent, 2) != ""`, schema.E_INVALID_INVARIANT, "Slice", unevaluable},
		{`name -> TrimPrefix(nonexistent) != ""`, schema.E_UNKNOWN_PROPERTY, "nonexistent", "takes a string as its argument, and argument 1 is"},
		{`LINES -> All |$l| { $l.nonexistent -> Len > 0 }`, schema.E_UNKNOWN_PROPERTY, "nonexistent", answersFalse},
		{`name.length > 0`, schema.E_INVALID_INVARIANT, "no members", "which has no members"},
		{`LINES.qty > 0`, schema.E_INVALID_INVARIANT, "list", "which has no members"},
		{`LINES -> All |$l| { $l.Len > 0 }`, schema.E_UNKNOWN_PROPERTY, "Len", answersFalse},
		{`$undefined > 0`, schema.E_INVALID_INVARIANT, "undefined variable", answersFalse},
		{`tags -> All |$myVar| { $myvar -> Len > 0 }`, schema.E_INVALID_INVARIANT, "undefined variable", answersFalse},
		{`$nAme -> Len > 0`, schema.E_INVALID_INVARIANT, "undefined variable", answersFalse},
		{`$lInes -> Len > 0`, schema.E_INVALID_NAME, "a relation is read by its declared name LINES", answersFalse},
		{`LINES -> Bogus > 0`, schema.E_INVALID_INVARIANT, "Bogus", unevaluable},
		{`LINES -> Len |$l| { $l.qty } > 0`, schema.E_INVALID_INVARIANT, "lambda", unevaluable},
		{`LINES -> All > 0`, schema.E_INVALID_INVARIANT, "lambda", unevaluable},
		{`name -> Substring(1, 2, 3) != ""`, schema.E_INVALID_INVARIANT, "argument", unevaluable},
		{`name -> TrimPrefix(1) != ""`, schema.E_INVALID_INVARIANT, "as its argument", "takes a string as its argument, and argument 1 is"},
		{`name -> TrimSuffix(1) != ""`, schema.E_INVALID_INVARIANT, "as its argument", "takes a string as its argument, and argument 1 is"},
		{`name -> StartsWith(1)`, schema.E_INVALID_INVARIANT, "as its argument", "takes a string as its argument, and argument 1 is"},
		{`name -> EndsWith(true)`, schema.E_INVALID_INVARIANT, "as its argument", "takes a string as its argument, and argument 1 is"},
		{`name -> Split(1) -> Len > 0`, schema.E_INVALID_INVARIANT, "as its argument", "takes a string as its argument, and argument 1 is"},
		{`tags -> Join(1) != ""`, schema.E_INVALID_INVARIANT, "as its argument", "takes a string as its argument, and argument 1 is"},
		{`name -> Replace(1, "b") != ""`, schema.E_INVALID_INVARIANT, "as its argument", "takes a string as its argument, and argument 1 is"},
		{`name -> Replace("a", 1) != ""`, schema.E_INVALID_INVARIANT, "as its argument", "takes a string as its argument, and argument 2 is"},
		{`name -> Substring("a") != ""`, schema.E_INVALID_INVARIANT, "as its argument", "Substring takes an integer as its argument, and argument 1"},
		{`name -> Substring(1, "b") != ""`, schema.E_INVALID_INVARIANT, "as its argument", "Substring takes an integer as its argument, and argument 2"},
		{`name -> Match("nor") -> Len > 0`, schema.E_INVALID_INVARIANT, "as its argument", unevaluable},
		{`name -> TrimPrefix(nil) != ""`, schema.E_INVALID_INVARIANT, "as its argument", "takes a string as its argument, and argument 1 is"},
		{`name -> Substring(nil) != ""`, schema.E_INVALID_INVARIANT, "as its argument", "Substring takes an integer as its argument, and argument 1"},
		{`name -> Substring(1, nil) != ""`, schema.E_INVALID_INVARIANT, "as its argument", "Substring takes an integer as its argument, and argument 2"},
		{`name -> Match(nil) -> Len > 0`, schema.E_INVALID_INVARIANT, "as its argument", unevaluable},
		{`tags -> Join(nil) != ""`, schema.E_INVALID_INVARIANT, "as its argument", "takes a string as its argument, and argument 1 is"},
		{`name -> Compare(MAIN_LINE) > 0`, schema.E_INVALID_INVARIANT, "as its argument", "cannot rank a string against a map"},
		{`name -> Min(MAIN_LINE) != ""`, schema.E_INVALID_INVARIANT, "as its argument", "cannot rank a string against a map"},
		{`name -> Max(MAIN_LINE) != ""`, schema.E_INVALID_INVARIANT, "as its argument", "cannot rank a string against a map"},
		{`note -> Lest |$x| { true }`, schema.E_INVALID_INVARIANT, "lambda parameter", unevaluable},
		{`name -> Filter |$c| { true } -> Len > 0`, schema.E_INVALID_INVARIANT, "takes a list", "takes a list, and its receiver is"},
		{`"abc" -> Contains("b")`, schema.E_INVALID_INVARIANT, "takes a list", "takes a list, and its receiver is"},
		{`1 -> All |$x| { true }`, schema.E_INVALID_INVARIANT, "takes a list", "takes a list, and its receiver is"},
		{`PLACED_BY -> Sort -> Len > 0`, schema.E_INVALID_INVARIANT, "takes a list", "takes a list, and its receiver is"},
		{`LINES -> Sort -> First.qty > 0`, schema.E_INVALID_INVARIANT, "Sort takes a list of values the total order ranks", "cannot rank"},
		{`tags -> Upper == "A"`, schema.E_INVALID_INVARIANT, "takes a string", "takes a string, and its receiver is"},
		{`LINES[0].qty[0] > 0`, schema.E_INVALID_INVARIANT, "a number cannot be indexed", "cannot be indexed"},
		{`MAIN_LINE.qty -> Upper != ""`, schema.E_INVALID_INVARIANT, "takes a string", "takes a string, and its receiver is"},
		{`name -> Abs > 0`, schema.E_INVALID_INVARIANT, "takes a number", "takes a number, and its receiver is"},
		{`MAIN_LINE.qty -> Len > 0`, schema.E_INVALID_INVARIANT, "takes a string, a list or a map", "Len takes a string, a list or a map, and its receiver is"},
		{`MAIN_LINE.qty -> Min == 1`, schema.E_INVALID_INVARIANT, "takes a list", "takes a list, and its receiver is"},
		{`LINES -> Map |$l| { $l.qty } -> Join(",") != ""`, schema.E_INVALID_INVARIANT, "list of strings", "takes a list of strings, and element"},
		{`tags -> Sum > 0`, schema.E_INVALID_INVARIANT, "list of numbers", "Sum takes a list of numbers, and element"},
		{`name in name`, schema.E_INVALID_INVARIANT, "in takes a list", "in takes a list as its right operand"},
		{`(name != "" ? { MAIN_LINE.qty : MAIN_LINE.qty }) -> Upper != ""`, schema.E_INVALID_INVARIANT, "takes a string", "takes a string, and its receiver is"},
		{`MAIN_LINE -> Max(1) != nil`, schema.E_INVALID_INVARIANT, "cannot be ordered", "cannot rank"},
		{`(name == "n")[0] != nil`, schema.E_INVALID_INVARIANT, "a boolean cannot be indexed", "cannot be indexed"},
		{`/re/[0] != nil`, schema.E_INVALID_INVARIANT, strayPattern, unevaluable},
		// The receiver is absent, so the evaluator refuses the stage after the fallback.
		{`(extras -> Default("none") -> First) == nil`, schema.E_INVALID_INVARIANT, "Default", "takes a list, and its receiver is"},
		{`(note -> Default(1)) -> Upper == "A"`, schema.E_INVALID_INVARIANT, "Default", "takes a string, and its receiver is"},
		// The receiver is present, so the fallback never fires and the evaluator cannot error.
		{`(tags -> Default([1]) -> First) == 1`, schema.E_INVALID_INVARIANT, "Default", answersFalse},
		{`(note -> Coalesce(1)) -> Upper == "A"`, schema.E_INVALID_INVARIANT, "Coalesce", "takes a string, and its receiver is"},
		{`(note -> Coalesce(nil, 1)) -> Upper == "A"`, schema.E_INVALID_INVARIANT, "Coalesce", "takes a string, and its receiver is"},
		// A disjoint alternative is refused wherever it stands.
		{`(note -> Coalesce((f1 ? { note : MAIN_LINE.qty }), 1)) -> Upper == "A"`, schema.E_INVALID_INVARIANT, "Coalesce", "takes a string, and its receiver is"},
		{`(note -> Coalesce(1, (f1 ? { note : MAIN_LINE.qty }))) -> Upper == "A"`, schema.E_INVALID_INVARIANT, "Coalesce", "takes a string, and its receiver is"},
		{`(note -> Lest { 1 }) -> Upper == "A"`, schema.E_INVALID_INVARIANT, "Lest", "takes a string, and its receiver is"},
		{`(extras -> Lest { "x" }) -> First == "x"`, schema.E_INVALID_INVARIANT, "Lest", "takes a list, and its receiver is"},
		{`(MAIN_LINE -> Then |$l| { $l.qty }) -> Upper != ""`, schema.E_INVALID_INVARIANT, "takes a string", "takes a string, and its receiver is"},
		// note is absent, so the boolean stands. name is present, so the invariant evaluates to a string.
		{`note -> Lest { true }`, schema.E_INVALID_INVARIANT, "Lest", holds},
		{`name -> Lest { true }`, schema.E_INVALID_INVARIANT, "Lest", "evaluates to a string"},
		{`(MAIN_LINE -> Lest { LINES[0].ITEM }).sku -> Len > 0`, schema.E_UNKNOWN_PROPERTY, "sku", answersFalse},
		{`(MAIN_LINE -> Coalesce(MAIN_LINE.ITEM)).qty == nil`, schema.E_UNKNOWN_PROPERTY, "qty", answersFalse},
		{`(MAIN_LINE -> Default(MAIN_LINE.ITEM)).sku -> Len > 0`, schema.E_UNKNOWN_PROPERTY, "sku", answersFalse},
		{`(ALT -> Default(OTHER)).extra == nil`, schema.E_UNKNOWN_PROPERTY, "extra", answersFalse},
		// The instance selects the alternative the evaluator refuses.
		{`(ABSENT_STAG -> Default(NTAG)).tag -> Upper != ""`, schema.E_INVALID_INVARIANT, "disjoint kinds", "takes a string, and its receiver is"},
		{`(OTHER -> Default(ALT)).other -> Len > 0`, schema.E_UNKNOWN_PROPERTY, "other", answersFalse},
		{`(f1 ? { MAIN_LINE : MAIN_LINE.ITEM }).qty == nil`, schema.E_UNKNOWN_PROPERTY, "qty", answersFalse},
		{`(LINES -> Default([MAIN_LINE.ITEM]) -> First).qty == nil`, schema.E_UNKNOWN_PROPERTY, "qty", answersFalse},
		// A non-empty list is not the empty-list wildcard.
		{`(LINES -> Default(["a", 1]) -> First).qty == nil`, schema.E_INVALID_INVARIANT, "Default", answersFalse},
		{`name -> Len -> Upper != ""`, schema.E_INVALID_INVARIANT, "takes a string", "takes a string, and its receiver is"},
		{`name -> Upper -> Abs > 0`, schema.E_INVALID_INVARIANT, "takes a number", "takes a number, and its receiver is"},
		{`(name -> StartsWith("n")) -> Abs > 0`, schema.E_INVALID_INVARIANT, "takes a number", "takes a number, and its receiver is"},
		{`(name -> TypeOf) -> Abs > 0`, schema.E_INVALID_INVARIANT, "takes a number", "takes a number, and its receiver is"},
		{`(tags -> Contains("a")) -> Upper != ""`, schema.E_INVALID_INVARIANT, "takes a string", "takes a string, and its receiver is"},
		{`(MAIN_LINE.qty -> Compare(1)) -> Upper != ""`, schema.E_INVALID_INVARIANT, "takes a string", "takes a string, and its receiver is"},
		{`(name -> Min("z")) -> Abs > 0`, schema.E_INVALID_INVARIANT, "takes a number", "takes a number, and its receiver is"},
		// A string ranks above a number, so Min yields the number.
		{`(name -> Min(1)) -> Upper != ""`, schema.E_INVALID_INVARIANT, "takes a string", "takes a string, and its receiver is"},
		{`(tags -> Join(",")) -> Abs > 0`, schema.E_INVALID_INVARIANT, "takes a number", "takes a number, and its receiver is"},
		{`(name -> IsNil) -> Len > 0`, schema.E_INVALID_INVARIANT, "takes a string, a list or a map", "Len takes a string, a list or a map, and its receiver is a boolean"},
		{`tags -> Max("z") != ""`, schema.E_INVALID_INVARIANT, "argument", "takes a scalar when it has an argument"},
		{`tags -> Min("z") != ""`, schema.E_INVALID_INVARIANT, "argument", "takes a scalar when it has an argument"},
		// A composite key is a list.
		{`REGION -> Upper != ""`, schema.E_INVALID_INVARIANT, "takes a string", "takes a string, and its receiver is"},
		{`REGION + "!" != ""`, schema.E_INVALID_INVARIANT, "+ takes", "+ takes two numbers, two strings or two lists, and its operands are a list and a string"},
		{`matrix -> Sum > 0`, schema.E_INVALID_INVARIANT, "list of numbers", "Sum takes a list of numbers, and element"},
		{`matrix -> Join(",") != ""`, schema.E_INVALID_INVARIANT, "list of strings", "takes a list of strings, and element"},
		{`CUSTOMERS -> Sum > 0`, schema.E_INVALID_INVARIANT, "list of numbers", "Sum takes a list of numbers, and element"},
		{`(f1 + f2) != nil`, schema.E_INVALID_INVARIANT, "+ takes", "+ takes two numbers, two strings or two lists, and its operands are a boolean and a boolean"},
		{`nil + 1 > 0`, schema.E_INVALID_INVARIANT, "+ takes", "+ takes two numbers, two strings or two lists, and its operands are nil and an integer"},
		{`(name + nil) != ""`, schema.E_INVALID_INVARIANT, "+ takes", "+ takes two numbers, two strings or two lists, and its operands are a string and nil"},
		{`(-nil) > 0`, schema.E_INVALID_INVARIANT, "unary - takes a number as its operand", "unary - takes a number as its operand, and it is nil"},
		{`nil - 1 > 0`, schema.E_INVALID_INVARIANT, "- takes a number as its left operand", "- takes two numbers, and its operands are nil and an integer"},
		{`nil * 1 > 0`, schema.E_INVALID_INVARIANT, "* takes a number as its left operand", "* takes two numbers, and its operands are nil and an integer"},
		{`nil / 1 > 0`, schema.E_INVALID_INVARIANT, "/ takes a number as its left operand", "/ takes two numbers, and its operands are nil and an integer"},
		{`nil % 1 > 0`, schema.E_INVALID_INVARIANT, "% takes an integer as its left operand", "% takes two integers, and its operands are nil and an integer"},
		{`1 - name > 0`, schema.E_INVALID_INVARIANT, "- takes a number as its right operand", "- takes two numbers, and its operands are an integer and a string"},
		{`MAIN_LINE.qty * f1 > 0`, schema.E_INVALID_INVARIANT, "* takes a number as its right operand", "* takes two numbers, and its operands are an integer and a boolean"},
		{`tags / 2 > 0`, schema.E_INVALID_INVARIANT, "/ takes a number as its left operand", "/ takes two numbers, and its operands are a list and an integer"},
		{`-name == "x"`, schema.E_INVALID_INVARIANT, "unary - takes a number as its operand", "unary - takes a number as its operand, and it is a string"},
		{`-MAIN_LINE == nil`, schema.E_INVALID_INVARIANT, "unary - takes a number as its operand", "unary - takes a number as its operand, and it is a map"},
		{`vec[0] % 2 == 0`, schema.E_INVALID_INVARIANT, "% takes an integer as its left operand", "% takes two integers, and its operands are a float and an integer"},
		{`MAIN_LINE.qty % 2.0 == 1`, schema.E_INVALID_INVARIANT, "% takes an integer as its right operand", "% takes two integers, and its operands are an integer and a float"},
		{`MAIN_LINE.qty % vec[2] == 0`, schema.E_INVALID_INVARIANT, "% takes an integer as its right operand", "% takes two integers, and its operands are an integer and a float"},
		{`(MAIN_LINE.qty * 1.5) % 2 == 0`, schema.E_INVALID_INVARIANT, "% takes an integer as its left operand", "% takes two integers, and its operands are a float and an integer"},
		{`(MAIN_LINE.qty + vec[0]) % 2 == 0`, schema.E_INVALID_INVARIANT, "% takes an integer as its left operand", "% takes two integers, and its operands are a float and an integer"},
		{`(MAIN_LINE.qty / 2.0) % 2 == 0`, schema.E_INVALID_INVARIANT, "% takes an integer as its left operand", "% takes two integers, and its operands are a float and an integer"},
		{`(vec[2] -> Floor) % 2 == 1`, schema.E_INVALID_INVARIANT, "% takes an integer as its left operand", "% takes two integers, and its operands are a float and an integer"},
		{`(vec[2] -> Abs) % 2 == 1`, schema.E_INVALID_INVARIANT, "% takes an integer as its left operand", "% takes two integers, and its operands are a float and an integer"},
		{`(-(vec[2])) % 2 == 1`, schema.E_INVALID_INVARIANT, "% takes an integer as its left operand", "% takes two integers, and its operands are a float and an integer"},
		{`name % 2 == 0`, schema.E_INVALID_INVARIANT, "% takes an integer as its left operand", "% takes two integers, and its operands are a string and an integer"},
		{`tags[1.0] == "beta"`, schema.E_INVALID_INVARIANT, "indexing takes an integer as its index", "indexing takes an integer as its index"},
		{`tags[vec[2] - 2.0] == "beta"`, schema.E_INVALID_INVARIANT, "indexing takes an integer as its index", "indexing takes an integer as its index"},
		{`tags["0"] == "alpha"`, schema.E_INVALID_INVARIANT, "indexing takes an integer as its index", "indexing takes an integer as its index"},
		{`tags[nil] == "alpha"`, schema.E_INVALID_INVARIANT, "indexing takes an integer as its index", "indexing takes an integer as its index"},
		{`tags[f2] == "alpha"`, schema.E_INVALID_INVARIANT, "indexing takes an integer as its index", "indexing takes an integer as its index"},
		{`name -> Substring(1.0) != ""`, schema.E_INVALID_INVARIANT, "Substring takes an integer as its argument", "Substring takes an integer as its argument, and argument 1"},
		{`name -> Substring(0, vec[2]) != ""`, schema.E_INVALID_INVARIANT, "Substring takes an integer as its argument", "Substring takes an integer as its argument, and argument 2"},
		{`!MAIN_LINE.qty`, schema.E_INVALID_INVARIANT, "! takes a boolean as its operand", "! takes a boolean as its operand, and it is"},
		{`!name`, schema.E_INVALID_INVARIANT, "! takes a boolean as its operand", "! takes a boolean as its operand, and it is"},
		{`!nil`, schema.E_INVALID_INVARIANT, "! takes a boolean as its operand", "! takes a boolean as its operand, and it is"},
		{`!tags`, schema.E_INVALID_INVARIANT, "! takes a boolean as its operand", "! takes a boolean as its operand, and it is"},
		{`MAIN_LINE.qty && f1`, schema.E_INVALID_INVARIANT, "&& takes a boolean as its left operand", "&& takes a boolean as its"},
		{`f1 && name`, schema.E_INVALID_INVARIANT, "&& takes a boolean as its right operand", "&& takes a boolean as its"},
		{`nil && f1`, schema.E_INVALID_INVARIANT, "&& takes a boolean as its left operand", "&& takes a boolean as its"},
		{`MAIN_LINE || f1`, schema.E_INVALID_INVARIANT, "|| takes a boolean as its left operand", "|| takes a boolean as its"},
		{`f2 || name`, schema.E_INVALID_INVARIANT, "|| takes a boolean as its right operand", "|| takes a boolean as its"},
		{`f2 || nil`, schema.E_INVALID_INVARIANT, "|| takes a boolean as its right operand", "|| takes a boolean as its"},
		{`name ? { true : false }`, schema.E_INVALID_INVARIANT, "a conditional takes a boolean as its condition", "takes a boolean as its condition"},
		{`MAIN_LINE.qty ? { true : false }`, schema.E_INVALID_INVARIANT, "a conditional takes a boolean as its condition", "takes a boolean as its condition"},
		{`nil ? { true : false }`, schema.E_INVALID_INVARIANT, "a conditional takes a boolean as its condition", "takes a boolean as its condition"},
		{`MAIN_LINE < 1`, schema.E_INVALID_INVARIANT, "< takes a value the total order ranks as its left operand", "< cannot rank"},
		{`1 >= MAIN_LINE`, schema.E_INVALID_INVARIANT, ">= takes a value the total order ranks as its right operand", ">= cannot rank"},
		{`MAIN_LINE <= MAIN_LINE`, schema.E_INVALID_INVARIANT, "<= takes a value the total order ranks as its left operand", "<= cannot rank"},
		{`LINES > LINES`, schema.E_INVALID_INVARIANT, "> takes a value the total order ranks as its left operand", "> cannot rank"},
		{`[[MAIN_LINE]] < [[MAIN_LINE]]`, schema.E_INVALID_INVARIANT, "< takes a value the total order ranks as its left operand", "< cannot rank"},
		{`[[MAIN_LINE], [MAIN_LINE]] -> Min != nil`, schema.E_INVALID_INVARIANT, "Min takes a list of values the total order ranks", "cannot rank"},
		{`[[MAIN_LINE], [MAIN_LINE]] -> Sort != nil`, schema.E_INVALID_INVARIANT, "Sort takes a list of values the total order ranks", "cannot rank"},
		{`LINES -> Compare(LINES) == 0`, schema.E_INVALID_INVARIANT, "Compare takes a value the total order ranks, and its receiver is not one", "cannot rank"},
		// A list ranks against a value of another kind by kind, so the evaluator answers what the checker
		// refuses.
		{`LINES < 1`, schema.E_INVALID_INVARIANT, "< takes a value the total order ranks as its left operand", answersFalse},
		{`LINES -> Compare("a") < 0`, schema.E_INVALID_INVARIANT, "Compare takes a value the total order ranks, and its receiver is not one", answersFalse},
		{`name -> Compare(LINES) > 0`, schema.E_INVALID_INVARIANT, "Compare takes a value the total order ranks as its argument", answersFalse},
		{`MAIN_LINE.qty =~ /9/`, schema.E_INVALID_INVARIANT, "=~ takes a string as its left operand", "=~ takes a string as its left operand"},
		{`nil =~ /a/`, schema.E_INVALID_INVARIANT, "=~ takes a string as its left operand", "=~ takes a string as its left operand"},
		{`tags !~ /a/`, schema.E_INVALID_INVARIANT, "!~ takes a string as its left operand", "!~ takes a string as its left operand"},
		{`name =~ "nor"`, schema.E_INVALID_INVARIANT, "=~ takes a pattern literal as its right operand", unevaluable},
		{`name !~ name`, schema.E_INVALID_INVARIANT, "!~ takes a pattern literal as its right operand", unevaluable},
		{`name =~ nil`, schema.E_INVALID_INVARIANT, "=~ takes a pattern literal as its right operand", unevaluable},
		{`name =~ (f1 ? { /a/ : /b/ })`, schema.E_INVALID_INVARIANT, "=~ takes a pattern literal as its right operand", answersFalse},
		{`/a/ == "a"`, schema.E_INVALID_INVARIANT, strayPattern, answersFalse},
		{`"a" in [/a/]`, schema.E_INVALID_INVARIANT, strayPattern, answersFalse},
		{`(/x/ -> TypeOf) == "pattern"`, schema.E_INVALID_INVARIANT, strayPattern, unevaluable},
		{`/a/ < "b"`, schema.E_INVALID_INVARIANT, strayPattern, unevaluable},
		{`[/b/, /a/] -> Sort -> Len == 2`, schema.E_INVALID_INVARIANT, strayPattern, unevaluable},
		{`(/a/ -> Compare("a")) == 0`, schema.E_INVALID_INVARIANT, strayPattern, unevaluable},
		{`(note -> Default(/a/)) == "a"`, schema.E_INVALID_INVARIANT, strayPattern, answersFalse},
		{`/a/`, schema.E_INVALID_INVARIANT, strayPattern, unevaluable},
		{`name`, schema.E_INVALID_INVARIANT, `on type "Order" evaluates to a string, and an invariant evaluates to a boolean`, "evaluates to a string"},
		{`MAIN_LINE.qty + 1`, schema.E_INVALID_INVARIANT, `evaluates to a number, and an invariant evaluates to a boolean`, "evaluates to an integer"},
		{`vec[0]`, schema.E_INVALID_INVARIANT, `evaluates to a number, and an invariant evaluates to a boolean`, "evaluates to a float"},
		{`tags`, schema.E_INVALID_INVARIANT, `evaluates to a list, and an invariant evaluates to a boolean`, "evaluates to a list"},
		{`MAIN_LINE`, schema.E_INVALID_INVARIANT, `evaluates to an instance, and an invariant evaluates to a boolean`, "evaluates to a map"},
		{`name -> Len`, schema.E_INVALID_INVARIANT, `evaluates to a number, and an invariant evaluates to a boolean`, "evaluates to an integer"},
		{`f1 ? { name : name }`, schema.E_INVALID_INVARIANT, `evaluates to a string, and an invariant evaluates to a boolean`, "evaluates to a string"},
		{`name -> len > 0`, schema.E_INVALID_INVARIANT, `unknown function "len"`, unevaluable},
		{`name -> LEN > 0`, schema.E_INVALID_INVARIANT, `unknown function "LEN"`, unevaluable},
		{`name -> typeOf == "string"`, schema.E_INVALID_INVARIANT, `unknown function "typeOf"`, unevaluable},
		{`tags -> all |$t| { true }`, schema.E_INVALID_INVARIANT, `unknown function "all"`, unevaluable},
		// Any word after -> is a function's name.
		{`name -> in > 0`, schema.E_INVALID_INVARIANT, `unknown function "in"`, unevaluable},
		{`name -> p > 0`, schema.E_INVALID_INVARIANT, `unknown function "p"`, unevaluable},
		{`name -> nil > 0`, schema.E_INVALID_INVARIANT, `unknown function "nil"`, unevaluable},
		{`name -> String > 0`, schema.E_INVALID_INVARIANT, `unknown function "String"`, unevaluable},
		{`name -> type > 0`, schema.E_INVALID_INVARIANT, `unknown function "type"`, unevaluable},
		{`name -> primary > 0`, schema.E_INVALID_INVARIANT, `unknown function "primary"`, unevaluable},
		{`(LINES -> Reduce(0) |$x, $x| { $x }) == 0`, schema.E_INVALID_INVARIANT, "Reduce binds $x twice", answersFalse},
		{`(LINES -> Reduce(0) |$1| { $1 }) == 0`, schema.E_INVALID_INVARIANT, "Reduce binds $1 twice", answersFalse},
		{`(LINES -> Reduce(0) |$0, $0| { $0 }) == 0`, schema.E_INVALID_INVARIANT, "Reduce binds $0 twice", answersFalse},
		{`nil[0] != nil`, schema.E_INVALID_INVARIANT, "nil cannot be indexed", answersFalse},
		{`nil -> Upper == ""`, schema.E_INVALID_INVARIANT, "Upper takes a string, and its receiver is not one", "takes a string, and its receiver is"},
		{`nil -> Substring(1) == nil`, schema.E_INVALID_INVARIANT, "Substring takes a string, and its receiver is not one", "takes a string, and its receiver is"},
		{`nil -> Match(/a/) -> Len == 0`, schema.E_INVALID_INVARIANT, "Match takes a string, and its receiver is not one", "takes a string, and its receiver is"},
		{`nil -> Lower == ""`, schema.E_INVALID_INVARIANT, "Lower takes a string, and its receiver is not one", "takes a string, and its receiver is"},
		{`nil -> Trim == ""`, schema.E_INVALID_INVARIANT, "Trim takes a string, and its receiver is not one", "takes a string, and its receiver is"},
		{`nil -> TrimPrefix("a") == ""`, schema.E_INVALID_INVARIANT, "TrimPrefix takes a string, and its receiver is not one", "takes a string, and its receiver is"},
		{`nil -> TrimSuffix("a") == ""`, schema.E_INVALID_INVARIANT, "TrimSuffix takes a string, and its receiver is not one", "takes a string, and its receiver is"},
		{`nil -> Split(",") -> Len == 0`, schema.E_INVALID_INVARIANT, "Split takes a string, and its receiver is not one", "takes a string, and its receiver is"},
		{`nil -> StartsWith("a")`, schema.E_INVALID_INVARIANT, "StartsWith takes a string, and its receiver is not one", "takes a string, and its receiver is"},
		{`nil -> EndsWith("a")`, schema.E_INVALID_INVARIANT, "EndsWith takes a string, and its receiver is not one", "takes a string, and its receiver is"},
		{`nil -> Replace("a", "b") == ""`, schema.E_INVALID_INVARIANT, "Replace takes a string, and its receiver is not one", "takes a string, and its receiver is"},
		{`nil -> Abs == 0`, schema.E_INVALID_INVARIANT, "Abs takes a number, and its receiver is not one", "takes a number, and its receiver is"},
		{`nil -> Floor == 0`, schema.E_INVALID_INVARIANT, "Floor takes a number, and its receiver is not one", "takes a number, and its receiver is"},
		{`nil -> Ceil == 0`, schema.E_INVALID_INVARIANT, "Ceil takes a number, and its receiver is not one", "takes a number, and its receiver is"},
		{`nil -> Round == 0`, schema.E_INVALID_INVARIANT, "Round takes a number, and its receiver is not one", "takes a number, and its receiver is"},
		{`nil -> Min == nil`, schema.E_INVALID_INVARIANT, "Min takes a list that holds an element, and its receiver is not one", "min of empty sequence"},
		{`nil -> Max == nil`, schema.E_INVALID_INVARIANT, "Max takes a list that holds an element, and its receiver is not one", "max of empty sequence"},
		{`([] -> Min) == nil`, schema.E_INVALID_INVARIANT, "Min takes a list that holds an element, and its receiver is not one", "min of empty sequence"},
		{`([] -> Max) == nil`, schema.E_INVALID_INVARIANT, "Max takes a list that holds an element, and its receiver is not one", "max of empty sequence"},
		{`([] -> Reduce |$a, $x| { $a }) == nil`, schema.E_INVALID_INVARIANT, "Reduce takes a list that holds an element, and its receiver is not one", "reduce of empty sequence"},
		{`(nil -> Sort -> Min) == nil`, schema.E_INVALID_INVARIANT, "Min takes a list that holds an element, and its receiver is not one", "min of empty sequence"},
		{`([] -> Map { $0 } -> Min) == nil`, schema.E_INVALID_INVARIANT, "Min takes a list that holds an element, and its receiver is not one", "min of empty sequence"},
		{`(name -> Min(nil)) -> Upper != ""`, schema.E_INVALID_INVARIANT, "Upper takes a string, and its receiver is not one", "Upper takes a string, and its receiver is nil"},
		{`(nil -> Min(name)) -> Upper != ""`, schema.E_INVALID_INVARIANT, "Upper takes a string, and its receiver is not one", "Upper takes a string, and its receiver is nil"},
		{`(nil -> Then { name }) -> Upper != ""`, schema.E_INVALID_INVARIANT, "Upper takes a string, and its receiver is not one", "Upper takes a string, and its receiver is nil"},
		{`([] -> First) -> Upper == "A"`, schema.E_INVALID_INVARIANT, "Upper takes a string, and its receiver is not one", "Upper takes a string, and its receiver is nil"},
		{`[][0] -> Upper != ""`, schema.E_INVALID_INVARIANT, "Upper takes a string, and its receiver is not one", "Upper takes a string, and its receiver is nil"},
		{`[][0][0] != nil`, schema.E_INVALID_INVARIANT, "nil cannot be indexed", answersFalse},
		{`tags -> All { ["a", "b"] }`, schema.E_INVALID_INVARIANT, "All takes a boolean as its body, and it is not one", "All takes a boolean as its body, and it is a list"},
		{`tags -> Any |$t| { $t }`, schema.E_INVALID_INVARIANT, "Any takes a boolean as its body, and it is not one", "Any takes a boolean as its body, and it is a string"},
		{`(tags -> Filter { nil } -> Len) == 0`, schema.E_INVALID_INVARIANT, "Filter takes a boolean as its body, and it is not one", "Filter takes a boolean as its body, and it is nil"},
		{`(tags -> Count { 1 }) == 0`, schema.E_INVALID_INVARIANT, "Count takes a boolean as its body, and it is not one", "Count takes a boolean as its body, and it is an integer"},
		{`tags -> AllOrNone { "x" }`, schema.E_INVALID_INVARIANT, "AllOrNone takes a boolean as its body, and it is not one", "AllOrNone takes a boolean as its body, and it is a string"},
		{`(name -> Max(tags)) != nil`, schema.E_INVALID_INVARIANT, "Max takes a scalar the total order ranks as its argument, and argument 1 is not one", "Max takes a scalar the total order ranks as its argument, and argument 1 is a list"},
		{`(name -> Min([1])) != nil`, schema.E_INVALID_INVARIANT, "Min takes a scalar the total order ranks as its argument, and argument 1 is not one", "Min takes a scalar the total order ranks as its argument, and argument 1 is a list"},
		{`(name -> Max(REGION)) != nil`, schema.E_INVALID_INVARIANT, "Max takes a scalar the total order ranks as its argument, and argument 1 is not one", "Max takes a scalar the total order ranks as its argument, and argument 1 is a list"},
		{`1 / 0 == 0`, schema.E_INVALID_INVARIANT, "integer division by zero", "division by zero"},
		{`MAIN_LINE.qty % 0 == 0`, schema.E_INVALID_INVARIANT, "modulo by zero", "modulo by zero"},
		{`(nil -> Reduce |$a, $b| { $a }) == nil`, schema.E_INVALID_INVARIANT, "Reduce takes a list that holds an element, and its receiver is not one", "reduce of empty sequence"},
		{`(f1 + MAIN_LINE.qty) != nil`, schema.E_INVALID_INVARIANT, "+ takes", "+ takes two numbers, two strings or two lists, and its operands are a boolean and an integer"},
		{`f1 -> Abs > 0`, schema.E_INVALID_INVARIANT, "takes a number", "takes a number, and its receiver is"},
		{`f1 -> Len > 0`, schema.E_INVALID_INVARIANT, "takes a string, a list or a map", "Len takes a string, a list or a map, and its receiver is a boolean"},
		{`MAIN_LINE -> Upper != ""`, schema.E_INVALID_INVARIANT, "takes a string", "takes a string, and its receiver is"},
		{`MAIN_LINE -> Abs > 0`, schema.E_INVALID_INVARIANT, "takes a number", "takes a number, and its receiver is"},
		{`(name != "" ? { name : name }) -> Abs > 0`, schema.E_INVALID_INVARIANT, "takes a number", "takes a number, and its receiver is"},
		{`LINES -> Sum > 0`, schema.E_INVALID_INVARIANT, "list of numbers", "takes a list of numbers, and element"},
		{`LINES -> Join(",") != ""`, schema.E_INVALID_INVARIANT, "list of strings", "takes a list of strings, and element"},
		{`PLACED_BY -> Default(0) -> Abs > 0`, schema.E_INVALID_INVARIANT, "Default", "takes a number, and its receiver is"},
		{`MAIN_LINE -> Compare("a") > 0`, schema.E_INVALID_INVARIANT, "total order", "cannot rank"},
		{`LINES -> Min != nil`, schema.E_INVALID_INVARIANT, "Min takes a list of values the total order ranks", "cannot rank"},
		{`MAIN_LINE[0] != nil`, schema.E_INVALID_INVARIANT, `type "Line" cannot be indexed`, "cannot be indexed"},
		// A union's types are deduplicated and ordered by identity, so it has one rendering.
		{`(STAG -> Default(NTAG)).nope != nil`, schema.E_UNKNOWN_PROPERTY, "(NumberTagged or StringTagged)", answersFalse},
		{`(NTAG -> Default(STAG)).nope != nil`, schema.E_UNKNOWN_PROPERTY, "(NumberTagged or StringTagged)", answersFalse},
		{`(STAG -> Default(STAG)).nope != nil`, schema.E_UNKNOWN_PROPERTY, `"nope" on type "StringTagged" in invariant`, answersFalse},
	}
	sources := make([]string, len(rows))
	for i, row := range rows {
		sources[i] = row.invariant
	}
	var held []string
	for i, j := range judgeAll(t, sources, orderScope(t, nil)) {
		row, got := rows[i], j.answers[0]
		at := slices.IndexFunc(j.issues, func(issue diagnostic.Issue) bool {
			return issue.Code() == row.code && strings.Contains(issue.Message(), row.want)
		})
		if assert.GreaterOrEqual(t, at, 0, "%s: no %s mentions %q: %v", row.invariant, row.code, row.want, j.issues) {
			assert.False(t, j.issues[at].Span().IsZero(), row.invariant)
		}
		switch row.evaluator {
		case answersFalse:
			assert.Equal(t, answer{}, got, row.invariant)
		case holds:
			assert.Equal(t, answer{holds: true}, got, row.invariant)
			held = append(held, row.invariant)
		case unevaluable:
		default:
			require.ErrorContains(t, got.err, row.evaluator, row.invariant)
		}
	}
	for _, j := range judgeAll(t, held, scopeOfProperties(nil)) {
		assert.Equal(t, answer{holds: true}, j.answers[0], "%s holds by what it read", j.source)
	}
}

// An expression of integer literals and operators is refused at load exactly when its evaluation errs.
func TestEvaluator_AnIntegerConstantErrsExactlyWhenTheLoadRefusesIt(t *testing.T) {
	raceskip.Skip(t)
	t.Parallel()
	atoms := []string{"0", "1", "-1", "2", "9223372036854775807", "-9223372036854775808"}
	// A second "/" on one line would close a regex literal.
	arithmetic := []string{"+", "-", "*", "/\n", "%"}
	values := slices.Clone(atoms)
	for _, a := range atoms {
		values = append(values, "-("+a+")")
		for _, op := range arithmetic {
			for _, b := range atoms {
				values = append(values, "("+a+" "+op+" "+b+")")
			}
		}
	}
	var sources []string
	for _, a := range values {
		for _, op := range arithmetic {
			for _, b := range []string{"0", "1", "-1", "(1 - 1)", "-9223372036854775808"} {
				sources = append(sources, a+" "+op+" "+b+" == 0", b+" "+op+" "+a+" != 0")
			}
		}
		// A comparison of two constants decides whether the filter keeps the element Min then takes.
		for _, op := range []string{"==", "!=", "<", "<=", ">", ">="} {
			sources = append(sources, "(tags -> Filter { "+a+" "+op+" 1 } -> Min) != nil")
		}
	}
	// The list holds an element, so a filter reads its body.
	assertRefusedWhereItErrs(t, judgeAll(t, sources, scopeOfProperties(map[string]any{"tags": []any{"a"}})))
}

// A chain is refused before Min exactly when the list that reaches Min holds no element.
func TestEvaluator_AListIsEmptyExactlyWhenTheLoadKnowsIt(t *testing.T) {
	raceskip.Skip(t)
	t.Parallel()
	chains := []string{"nil", "[]", "[nil]", "[[]]", "[nil, nil]", "[[], nil]", "[[nil]]", "[[[]]]", "[[], []]", "[[nil], []]", "[[nil], nil]"}
	stages := []string{
		"Sort", "Reverse", "Unique", "Compact", "Flatten", "Map { $0 }", "Map { nil }", "Map { [] }",
		"Filter { false }", "Filter { 1 > 2 }", "Filter { true }", "Default([])", "Default([nil])", "Coalesce(nil, [])",
		"Lest { [] }", "Then { $0 }", "With { $0 }",
	}
	longest := chains
	for range 2 {
		var longer []string
		for _, c := range longest {
			for _, s := range stages {
				longer = append(longer, "("+c+" -> "+s+")")
			}
		}
		chains, longest = append(chains, longer...), longer
	}
	sources := make([]string, len(chains))
	for i, c := range chains {
		sources[i] = "((" + c + ") -> Min) == nil || true"
	}
	assertRefusedWhereItErrs(t, judgeAll(t, sources, scopeOfProperties(nil)))
}

func assertRefusedWhereItErrs(tb testing.TB, all []judged) {
	tb.Helper()
	refused := 0
	for _, j := range all {
		assert.Equal(tb, j.answers[0].err != nil, j.refused(), "%s: the load draws %v, and its evaluation %v", j.source, j.issues, j.answers[0].err)
		if j.refused() {
			refused++
		}
	}
	assert.True(tb, 0 < refused && refused < len(all), "%d of %d expressions refused: the domain decides nothing", refused, len(all))
}

// An expression refused at a position where every claim makes an error errs there on each scope.
func TestEvaluator_ErrsOnEveryInstanceWhereTheLoadRefusesAnOperand(t *testing.T) {
	raceskip.Skip(t)
	t.Parallel()
	atoms := []string{
		"nil", "0", "1", "1.5", `"a"`, "true", "false", "$0", "[]", "[nil]", "[0]", `["a"]`, "[[]]", "[[], nil]", "[[nil], 1]",
		"name", "f1", "tags", "matrix", "vec", "MAIN_LINE", "MAIN_LINE.id", "MAIN_LINE.qty", "MAIN_LINE.tags", "LINES", "PLACED_BY", "REGION",
		"[LINES, 1]", "[[MAIN_LINE], 1]", "[[[MAIN_LINE], 1]]",
	}
	values := slices.Clone(atoms)
	for _, a := range atoms {
		for _, stage := range []string{
			"First", "Last", "Sort", "Reverse", "Unique", "Compact", "Flatten", "Map { $0 }", "Filter { false }", "Filter { true }",
			"Len", "Upper", "Abs", "Match(/zz/)", "IsNil", "Sum", "Min", "Max", "Reduce { $0 }", "Reduce { $1 }",
		} {
			values = append(values, "("+a+" -> "+stage+")")
		}
		values = append(values, "("+a+")[0]", "-("+a+")", "!("+a+")")
		for _, b := range []string{"nil", "0", "1.5", `"a"`, "[]", `["a"]`, "[[]]", "name", "tags", "LINES"} {
			values = append(values,
				"("+a+" -> Default("+b+"))", "("+a+" -> Coalesce(nil, "+b+"))", "("+a+" -> Lest { "+b+" })",
				"("+a+" -> Then { "+b+" })", "("+a+" -> With { "+b+" })", "("+a+" -> Reduce("+b+") { $0 })",
				"("+a+" -> Min("+b+"))", "("+a+" -> Max("+b+"))", "("+a+" + "+b+")", "(f1 ? { "+a+" : "+b+" })",
			)
		}
	}
	alone := make([]string, len(values))
	for i, v := range values {
		alone[i] = "(" + v + ") == nil || true"
	}
	// A full order, one with its lists empty, and one that holds little but its key.
	scopes := []*eval.Scope{
		orderScope(t, nil),
		orderScope(t, map[string]any{"tags": []any{}, "matrix": []any{[]any{}}, "f1": false}),
		scopeOfProperties(map[string]any{"id": "o1", "f1": true, "LINES": []any{}, "CUSTOMERS": []any{}}),
	}
	var sources []string
	for i, j := range judgeAll(t, alone) {
		if j.refused() {
			continue
		}
		v := values[i]
		sources = append(sources,
			"(("+v+") -> Upper) == nil", "(("+v+") -> Abs) == nil", "1 % ("+v+") == 0", "1 /\n("+v+") == 0",
			"("+v+") + [1] == nil", "("+v+") + \"a\" == nil", "("+v+") && true",
			"(("+v+") -> Min) == nil", "(("+v+") -> Compact -> Min) == nil", "(("+v+") -> Flatten -> Min) == nil",
			"(("+v+") -> Default([1]) -> Min) == nil", "(("+v+") -> First -> Upper) == nil",
			// Every composed child has an id, so only a value that is no instance reads nil here.
			"(("+v+").id -> Upper) == nil", "((("+v+") -> First).id -> Upper) == nil",
			// Only a value that is never nil leaves this list empty.
			"([1] -> Filter |$z| { (("+v+") -> Then { 0 }) != 0 } -> Min) == 1",
			"([1] -> Filter |$z| { (("+v+") -> Min -> Then { 0 }) != 0 } -> Min) == 1",
		)
	}
	refused := 0
	for _, j := range judgeAll(t, sources, scopes...) {
		// Three rules refuse by kind what an evaluation may answer: a guard's alternatives agree, the order ranks
		// no instance, and a member is read only from a value whose every alternative has members.
		byKind := slices.ContainsFunc(j.issues, func(issue diagnostic.Issue) bool {
			return strings.Contains(issue.Message(), "of its receiver's kind") || strings.Contains(issue.Message(), "the total order ranks") ||
				strings.Contains(issue.Message(), "is read from a value that may be")
		})
		if !j.refused() || byKind {
			continue
		}
		refused++
		for i, answer := range j.answers {
			require.Error(t, answer.err, "%s: refused with %v, and it evaluates on scope %d", j.source, j.issues, i)
		}
	}
	assert.Positive(t, refused, "no position was refused: the positions decide nothing")
}
