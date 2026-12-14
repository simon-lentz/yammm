package eval_test

import (
	"testing"

	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance/internal/eval"
	"github.com/simon-lentz/yammm/internal/expr"
)

// $self reads the same wrapped values the property lookup reads.
func TestPropertyScopeFromMap_BindsSelfWithoutRewrapping(t *testing.T) {
	// AllocsPerRun refuses to run in a parallel test.
	m := map[string]any{"x": int64(1), "nested": map[string]any{"y": "z"}, "xs": []any{int64(1), int64(2)}}
	scope := eval.PropertyScopeFromMap(m)

	self, ok := scope.Lookup("self")
	if !ok {
		t.Fatal("$self is not bound")
	}
	sm, ok := self.Any().(immutable.Properties)
	if !ok {
		t.Fatalf("$self is %T, want a map", self.Any())
	}
	viaSelf, _ := sm.Get("x")
	viaProp, _ := scope.Lookup("x")
	if viaSelf != viaProp {
		t.Error("$self.x and the property lookup do not share one wrapped value")
	}
	nestedSelf, _ := sm.Get("nested")
	nestedProp, _ := scope.Lookup("nested")
	ns, _ := nestedSelf.Any().(immutable.Properties)
	np, _ := nestedProp.Any().(immutable.Properties)
	ys, _ := ns.Get("y")
	yp, _ := np.Get("y")
	if ys != yp || ys.Any() != "z" {
		t.Error("$self.nested.y and the property lookup do not share one wrapped value")
	}

	ev := eval.NewEvaluator()
	got, err := ev.Evaluate(t.Context(), expr.SExpr{expr.Op("."), expr.SExpr{expr.Op("$"), expr.NewLiteral("self")}, expr.NewLiteral("x")}, scope)
	if err != nil || got != int64(1) {
		t.Errorf("$self.x = %v, %v; want 1", got, err)
	}

	// On 40 properties the one wrap is about 405 allocations and the scope's own cost under 20. A second wrap
	// would add about 400.
	big := map[string]any{}
	for i := range 40 {
		big["p"+string(rune('a'+i%26))+string(rune('a'+i/26))] = map[string]any{"x": int64(i), "y": "s", "z": []any{int64(1), int64(2), int64(3)}}
	}
	oneWrap := testing.AllocsPerRun(20, func() { _ = immutable.WrapProperties(big) })
	twoWraps := testing.AllocsPerRun(20, func() {
		_ = immutable.WrapProperties(big)
		_ = immutable.Wrap(big)
	})
	scoped := testing.AllocsPerRun(20, func() { _ = eval.PropertyScopeFromMap(big) })
	if scoped > oneWrap+20 || scoped >= twoWraps {
		t.Errorf("PropertyScopeFromMap allocates %v; one wrap is %v and the old two-wrap construction %v", scoped, oneWrap, twoWraps)
	}
}
