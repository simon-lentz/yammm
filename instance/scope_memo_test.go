package instance

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/schema"
)

// A parent's scope holds each child's memo, and allocations stand in for time because they are deterministic.
func TestScope_IsMemoisedAndLinearInDepth(t *testing.T) {
	const n = 6
	allocs := func(depth int) float64 {
		s, raw := chainSchemaAndInstance(t, depth)
		v := NewValidator(s)
		if _, err := v.ValidateOne(t.Context(), "L0", RawInstance{Properties: raw}); err != nil {
			t.Fatalf("depth %d: %v", depth, err)
		}
		return testing.AllocsPerRun(20, func() {
			_, _ = v.ValidateOne(t.Context(), "L0", RawInstance{Properties: raw})
		})
	}
	// Under linear growth each equal step of depth costs the same. A bound on the ratio of totals would admit
	// the quadratic shape, which still only doubles from depth 6 to 12.
	a, b, c := allocs(n), allocs(2*n), allocs(3*n)
	first, second := b-a, c-b
	if first <= 0 {
		t.Fatalf("allocations did not grow with depth: %.0f, %.0f, %.0f", a, b, c)
	}
	// Measured: 544 then 552 with the memo, and 1,090 then 1,458 without it.
	if growth := second / first; growth > 1.15 {
		t.Errorf("allocations at depths %d, %d, %d are %.0f, %.0f, %.0f: deltas %.0f then %.0f (%.2fx), want equal deltas",
			n, 2*n, 3*n, a, b, c, first, second, growth)
	}
}

func TestScope_ParentHoldsTheChildsMemo(t *testing.T) {
	s, raw := chainSchemaAndInstance(t, 2)
	v := NewValidator(s)
	root, err := v.ValidateOne(t.Context(), "L0", RawInstance{Properties: raw})
	if err != nil {
		t.Fatal(err)
	}
	var child ValidInstance
	for c := range root.Composed("NEXT") {
		child = c
	}
	if child.IsZero() {
		t.Fatal("no NEXT composition on the root")
	}
	childMemo := v.scopeOf(child)
	entry, ok := v.scopeOf(root).Get("NEXT")
	if !ok {
		t.Fatal("the root's scope has no entry under the composition's name")
	}
	parentHeld := entry.Any()
	if entriesPointer(parentHeld) != entriesPointer(childMemo) {
		t.Error("the parent's scope holds a copy of the child's scope, not its memo")
	}
	if entriesPointer(v.scopeOf(child)) != entriesPointer(childMemo) {
		t.Error("scopeOf built the child's scope twice")
	}
}

func entriesPointer(m any) uintptr {
	rv := reflect.ValueOf(m)
	if rv.Kind() != reflect.Struct {
		return 0
	}
	return rv.FieldByName("entries").Pointer()
}

// chainSchemaAndInstance builds L0 -> NEXT (one) L1 and so on to L<depth>, each with an invariant that reads
// its child, and one instance of it.
func chainSchemaAndInstance(t *testing.T, depth int) (schema.Schema, map[string]any) {
	t.Helper()
	var sb strings.Builder
	sb.WriteString("schema \"chain\"\n\n")
	for i := depth; i >= 0; i-- {
		kind := "part type"
		if i == 0 {
			kind = "type"
		}
		fmt.Fprintf(&sb, "%s L%d {\n\tid String primary\n\tn Integer\n", kind, i)
		if i < depth {
			fmt.Fprintf(&sb, "\t*-> NEXT (one) L%d\n\t! \"m\" NEXT.n >= 0\n", i+1)
		}
		sb.WriteString("}\n\n")
	}
	s, err := schema.LoadString(t.Context(), sb.String(), "chain.yammm")
	if err != nil {
		t.Fatal(err)
	}
	var build func(i int) map[string]any
	build = func(i int) map[string]any {
		m := map[string]any{"id": fmt.Sprintf("k%d", i), "n": int64(i)}
		if i < depth {
			m["next"] = []any{build(i + 1)}
		}
		return m
	}
	return s, build(0)
}
