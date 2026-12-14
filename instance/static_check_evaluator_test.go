package instance

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance/internal/eval"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/yammmtest/sourcetest"
	"github.com/simon-lentz/yammm/schema"
)

// judged is one expression judged by both layers: what the load refuses it
// for, and the error its evaluation draws on each scope.
type judged struct {
	source  string
	refusal string
	errs    []error
}

// judgeAll judges every source by the load and by its evaluation over each
// scope. The sources load in batches, each one invariant of one schema, so a
// batch's issues stay under the load's issue limit.
func judgeAll(t *testing.T, sources []string, scopes []eval.Scope) []judged {
	t.Helper()
	var out []judged
	for batch := range slices.Chunk(sources, 20) {
		out = append(out, judgeBatch(t, batch, scopes)...)
	}
	return out
}

// judgeBatch names each expression by its index, which every issue quotes.
func judgeBatch(t *testing.T, sources []string, scopes []eval.Scope) []judged {
	t.Helper()
	var src strings.Builder
	src.WriteString(contractBase)
	for i, e := range sources {
		fmt.Fprintf(&src, "    ! \"e%d\" %s\n", i, e)
	}
	src.WriteString("}\n")

	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), src.String(), "s.yammm", schema.WithWarnings(warn))
	})
	if res.LimitReached() {
		t.Fatal("a batch reached the issue limit")
	}
	out := make([]judged, len(sources))
	for is := range res.Issues() {
		_, rest, ok := strings.Cut(is.Message(), `invariant "e`)
		index, _, _ := strings.Cut(rest, `"`)
		i, err := strconv.Atoi(index)
		if !ok || err != nil {
			t.Fatalf("an issue names no expression: %s at %s", is.Message(), is.Span())
		}
		out[i].refusal += is.Message() + "\n"
	}

	file, issues := parse.Parse([]byte(src.String()), sourcetest.ID("s.yammm"))
	if len(issues) != 0 {
		t.Fatalf("the expressions do not parse: %v", issues)
	}
	order := file.Types[slices.IndexFunc(file.Types, func(ty *parse.TypeDecl) bool { return ty.Name == "Order" })]
	ev := eval.NewEvaluator()
	for i, inv := range order.Invariants {
		out[i].source = sources[i]
		out[i].errs = evaluations(t.Context(), ev, inv.Expr, scopes)
	}
	return out
}

func evaluations(ctx context.Context, ev *eval.Evaluator, e expr.Expression, scopes []eval.Scope) []error {
	errs := make([]error, len(scopes))
	for i, scope := range scopes {
		_, errs[i] = ev.EvaluateBool(ctx, e, scope)
	}
	return errs
}

// contractScopes are the members of a full order, of one with its lists empty
// and of one that holds its key alone.
func contractScopes(t *testing.T) []eval.Scope {
	t.Helper()
	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), contractSource(""), "s.yammm", schema.WithWarnings(warn))
	})
	if err := diagtest.Err(res); err != nil {
		t.Fatal(err)
	}
	s, err := schema.LoadString(t.Context(), contractSource(""), "s.yammm")
	if err != nil {
		t.Fatal(err)
	}
	v := NewValidator(s)
	bare := goodOrder()
	bare["tags"], bare["matrix"], bare["f1"] = []any{}, []any{[]any{}}, false
	scopes := []eval.Scope{eval.PropertyScopeOf(immutable.WrapProperties(map[string]any{
		"id": "o1", "f1": true, "LINES": []any{}, "CUSTOMERS": []any{},
	}))}
	for _, order := range []map[string]any{goodOrder(), bare} {
		valid, err := v.ValidateOne(t.Context(), "Order", RawInstance{Properties: order})
		if err != nil {
			t.Fatal(err)
		}
		scopes = append(scopes, eval.PropertyScopeOf(v.scopeOf(valid)))
	}
	return scopes
}

// The check folds integer constants as the evaluator computes them, so an
// expression of integer literals and integer operators is refused at load
// exactly when its evaluation errs.
func TestStaticCheck_IntegerConstantsFoldAsTheyEvaluate(t *testing.T) {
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
		// A comparison of two constants is a constant, so it decides whether
		// the filter keeps the element Min then takes.
		for _, op := range []string{"==", "!=", "<", "<=", ">", ">="} {
			sources = append(sources, "(tags -> Filter { "+a+" "+op+" 1 } -> Min) != nil")
		}
	}
	// One scope whose list holds an element, so a filter reads its body.
	scope := eval.PropertyScopeOf(immutable.WrapProperties(map[string]any{"tags": []any{"a"}}))
	refused := 0
	for _, j := range judgeAll(t, sources, []eval.Scope{scope}) {
		if (j.refusal != "") != (j.errs[0] != nil) {
			t.Errorf("%s: the load answers %q, its evaluation %v", j.source, j.refusal, j.errs[0])
		}
		if j.refusal != "" {
			refused++
		}
	}
	if refused == 0 || refused == len(sources) {
		t.Errorf("%d of %d expressions refused: the domain decides nothing", refused, len(sources))
	}
}

// A chain of collection functions over literals of nil and lists is refused
// before Min exactly when the list that reaches Min holds no element.
func TestStaticCheck_AListIsKnownEmptyExactlyWhenItIs(t *testing.T) {
	raceskip.Skip(t)
	t.Parallel()
	chains := []string{"nil", "[]", "[nil]", "[[]]", "[nil, nil]", "[[], nil]", "[[nil]]", "[[[]]]", "[[], []]", "[[nil], []]", "[[nil], nil]"}
	stages := []string{
		"Sort", "Reverse", "Unique", "Compact", "Flatten", "Map { $0 }", "Map { nil }", "Map { [] }",
		"Filter { false }", "Filter { 1 > 2 }", "Filter { true }", "Default([])", "Default([nil])", "Coalesce(nil, [])",
		"Lest { [] }", "Then { $0 }", "With { $0 }",
	}
	var sources []string
	for range 3 {
		var longer []string
		for _, c := range chains {
			sources = append(sources, "(("+c+") -> Min) == nil || true")
			for _, s := range stages {
				longer = append(longer, "("+c+" -> "+s+")")
			}
		}
		chains = longer
		if len(chains) > 4000 {
			break
		}
	}
	refused := 0
	for _, j := range judgeAll(t, sources, []eval.Scope{eval.PropertyScopeOf(immutable.Properties{})}) {
		if (j.refusal != "") != (j.errs[0] != nil) {
			t.Errorf("%s: the load answers %q, its evaluation %v", j.source, j.refusal, j.errs[0])
		}
		if j.refusal != "" {
			refused++
		}
	}
	if refused == 0 || refused == len(sources) {
		t.Errorf("%d of %d chains refused: the domain decides nothing", refused, len(sources))
	}
}

// What the check claims of a value holds on every instance: an expression that
// loads alone, and is refused at a position every claim there makes an error,
// errs there on each scope.
func TestStaticCheck_EveryClaimHoldsOnEveryInstance(t *testing.T) {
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
	scopes := contractScopes(t)
	var sources []string
	for i, j := range judgeAll(t, alone, scopes) {
		if j.refusal != "" {
			continue
		}
		v := values[i]
		sources = append(sources,
			"(("+v+") -> Upper) == nil", "(("+v+") -> Abs) == nil", "1 % ("+v+") == 0", "1 /\n("+v+") == 0",
			"("+v+") + [1] == nil", "("+v+") + \"a\" == nil", "("+v+") && true",
			"(("+v+") -> Min) == nil", "(("+v+") -> Compact -> Min) == nil", "(("+v+") -> Flatten -> Min) == nil",
			"(("+v+") -> Default([1]) -> Min) == nil", "(("+v+") -> First -> Upper) == nil",
			// Every composed child has an id, so only a value that is no
			// instance reads nil here.
			"(("+v+").id -> Upper) == nil", "((("+v+") -> First).id -> Upper) == nil",
			// Only a value that is never nil leaves this list empty.
			"([1] -> Filter |$z| { (("+v+") -> Then { 0 }) != 0 } -> Min) == 1",
			"([1] -> Filter |$z| { (("+v+") -> Min -> Then { 0 }) != 0 } -> Min) == 1",
		)
	}
	refused := 0
	for _, j := range judgeAll(t, sources, scopes) {
		// Two rules refuse by kind what an evaluation may answer: a guard's
		// alternatives agree, and the order ranks no instance.
		if j.refusal == "" || strings.Contains(j.refusal, "of its receiver's kind") || strings.Contains(j.refusal, "the total order ranks") {
			continue
		}
		refused++
		if i := slices.Index(j.errs, nil); i >= 0 {
			t.Errorf("%s: refused with %q, and it evaluates on scope %d", j.source, j.refusal, i)
		}
	}
	if refused == 0 {
		t.Error("no position was refused: the positions decide nothing")
	}
}
