package schema_test

import (
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
)

// TestLoad_AConflictACycleHoldsApartIsTheCycles holds a pair of definitions
// that two members of an inheritance cycle hold apart to the cycle's one issue:
// removing either extends reference inside the cycle moves the conflict to a
// member, so a type below the cycle draws none, whatever else it reaches. A
// definition from outside the cycle meets the cycle's at the type below
// whatever the edit, so that conflict is reported there.
func TestLoad_AConflictACycleHoldsApartIsTheCycles(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, source string
		want         map[diag.Code]int
	}{
		{"properties", `schema "s"
type A extends B { id String primary  x String }
type B extends A { x Integer }
type C extends A, B { }
`, map[diag.Code]int{diag.E_INHERIT_CYCLE: 1}},
		{"invariants", `schema "s"
abstract type X1 { n Integer ! "m" n > 1 }
abstract type X2 { n Integer ! "m" n > 2 }
abstract type A extends B, X1 { }
abstract type B extends A, X2 { }
abstract type C extends A, B { }
`, map[diag.Code]int{diag.E_INHERIT_CYCLE: 1}},
		{"relations", `schema "s"
type X { id String primary }
type Y { id String primary }
abstract type A extends B { --> R (one) X }
abstract type B extends A { --> R (one) Y }
type C extends A, B { id String primary }
`, map[diag.Code]int{diag.E_INHERIT_CYCLE: 1}},
		{"a definition from outside the cycle", `schema "s"
type A extends B { id String primary  x String }
type B extends A { }
abstract type X { x Integer }
type C extends A, X { }
`, map[diag.Code]int{diag.E_INHERIT_CYCLE: 1, diag.E_PROPERTY_CONFLICT: 1}},
		// Removing A's reference to B makes B meet both, which C does not
		// reach; removing B's makes A meet both, so the cycle decides C's pair.
		{"properties the type below also reaches outside the cycle", `schema "s"
abstract type D { x Integer }
abstract type E { x String }
abstract type A extends B, D { }
abstract type B extends A, E { }
abstract type C extends D, E, A { }
`, map[diag.Code]int{diag.E_INHERIT_CYCLE: 1}},
		{"invariants the type below also reaches outside the cycle", `schema "s"
abstract type X1 { n Integer ! "m" n > 1 }
abstract type X2 { n Integer ! "m" n > 2 }
abstract type A extends B, X1 { }
abstract type B extends A, X2 { }
abstract type C extends X1, X2, A { }
`, map[diag.Code]int{diag.E_INHERIT_CYCLE: 1}},
		{"relations the type below also reaches outside the cycle", `schema "s"
type X { id String primary }
type Y { id String primary }
abstract type D { --> R (one) X }
abstract type E { --> R (one) Y }
abstract type A extends B, D { }
abstract type B extends A, E { }
type C extends D, E, A { id String primary }
`, map[diag.Code]int{diag.E_INHERIT_CYCLE: 1}},
		{"a type below both members and both outside supertypes", `schema "s"
abstract type D { x Integer }
abstract type E { x String }
abstract type M1 extends M2, D { }
abstract type M2 extends M1, E { }
abstract type T extends M1, M2, D, E { }
`, map[diag.Code]int{diag.E_INHERIT_CYCLE: 1}},
		{"an invariant an outside supertype replaces", `schema "s"
abstract type P1 { n Integer ! "m" n > 1 }
abstract type P2 { n Integer ! "m" n > 2 }
abstract type Z { n Integer ! "m" n > 1 }
abstract type W extends Z { ! "m" n > 2 }
abstract type M1 extends M2, P1 { }
abstract type M2 extends M1, P2 { }
abstract type T extends M1, M2, W { }
`, map[diag.Code]int{diag.E_INHERIT_CYCLE: 1}},
		{"a pair two cycles each hold apart", `schema "s"
type X { id String primary }
type Y { id String primary }
abstract type A1 extends A2 { --> R (one) X }
abstract type A2 extends A1 { --> R (one) Y }
abstract type B1 extends B2 { --> R (one) X }
abstract type B2 extends B1 { --> R (one) Y }
type T extends A1, A2, B1, B2 { id String primary }
`, map[diag.Code]int{diag.E_INHERIT_CYCLE: 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadString(t.Context(), tt.source, tt.name+".yammm", schema.WithWarnings(warn))
			})
			got := make(map[diag.Code]int)
			for issue := range res.Issues() {
				got[issue.Code()]++
			}
			if len(got) != len(tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
			for code, n := range tt.want {
				if got[code] != n {
					t.Errorf("got %v, want %v", got, tt.want)
					break
				}
			}
		})
	}
}
