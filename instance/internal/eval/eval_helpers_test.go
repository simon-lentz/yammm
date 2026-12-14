package eval_test

import (
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/instance/internal/eval"
	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

func lit(v any) expr.Expression { return expr.NewLiteral(v) }

// sx builds an S-expression: sx("+", lit(1), lit(2)).
func sx(op string, children ...expr.Expression) expr.SExpr {
	s := expr.SExpr{expr.Op(op)}
	return append(s, children...)
}

// list builds a list expression whose elements are the given values.
func list(vals ...any) expr.SExpr {
	s := expr.SExpr{expr.Op("[]")}
	for _, v := range vals {
		s = append(s, expr.NewLiteral(v))
	}
	return s
}

// evalEq evaluates e in an empty scope and reports any difference from want.
func evalEq(t *testing.T, e expr.Expression, want any) {
	t.Helper()
	result, err := eval.NewEvaluator().Evaluate(t.Context(), e, eval.EmptyScope())
	if err != nil {
		t.Fatalf("Evaluate(%v): %v", e, err)
	}
	yammmtest.Diff(t, want, result)
}

// evalErrIs requires an error whose whole text is want.
func evalErrIs(t *testing.T, e expr.Expression, want string) {
	t.Helper()
	got, err := eval.NewEvaluator().Evaluate(t.Context(), e, eval.EmptyScope())
	if err == nil || err.Error() != want {
		t.Errorf("Evaluate(%v) = %v, %v; want the error %q", e, got, err, want)
	}
}

// evalErr requires an error whose text holds substr.
func evalErr(t *testing.T, e expr.Expression, substr string) {
	t.Helper()
	_, err := eval.NewEvaluator().Evaluate(t.Context(), e, eval.EmptyScope())
	if err == nil {
		t.Fatalf("Evaluate(%v): want error containing %q, got nil", e, substr)
	}
	if substr != "" && !strings.Contains(err.Error(), substr) {
		t.Errorf("Evaluate(%v) error = %q; want substring %q", e, err, substr)
	}
}
