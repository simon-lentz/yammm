package schema_test

import (
	"testing"

	"github.com/simon-lentz/yammm/diag"
)

// The type is the one where two definitions that do not unify first meet. One that meets the same pair again,
// through another supertype or further down, draws nothing.
func TestInvariant_AConflictIsReportedWhereItForms(t *testing.T) {
	t.Parallel()
	const head = `schema "main"
abstract type P {
	x Integer
	! "m" x == 1
}
abstract type Q {
	x Integer
	! "m" x == 2
}
`
	rows := []struct {
		name, body string
		where      []string
	}{
		{"a diamond whose branches keep each definition", `
abstract type C extends P, Q { y Integer }
abstract type E extends Q, P { z Integer }
type D extends C, E { id String primary }`, []string{`"C"`, `"E"`}},
		{"a definition equal to the rival", `
abstract type R {
	x Integer
	! "m" x == 2
}
abstract type G extends P, Q { y Integer }
type H extends G, R { id String primary }`, []string{`"G"`}},
		{"a pair met again below a type that only carries it", `
abstract type C extends P, Q { y Integer }
abstract type X extends C { z Integer }
abstract type Q2 extends Q { w Integer }
type Y extends X, Q2 { id String primary }`, []string{`"C"`}},
		{"a new rival below a judged pair", `
abstract type S {
	x Integer
	! "m" x == 3
}
abstract type C extends P, Q { y Integer }
type D extends C, S { id String primary }`, []string{`"C"`, `"D"`}},
		{"two subtypes of one judged pair each meet a new rival", `
abstract type R3 {
	x Integer
	! "m" x == 3
}
abstract type X9 {
	x Integer
	! "m" x == 9
}
abstract type X8 {
	x Integer
	! "m" x == 8
}
abstract type Z9 {
	x Integer
	! "m" x == 9
}
abstract type S1 extends P, Q, R3 { y Integer }
abstract type T extends S1, X9 { z Integer }
abstract type U extends S1, X8 { w Integer }
type V extends T, Z9 { id String primary }`, []string{`"S1"`, `"T"`, `"U"`}},
		{"a judged pair carried through a later supertype", `
abstract type C extends P, Q { y Integer }
abstract type Z { z Integer }
abstract type X extends Z, C { v Integer }
abstract type Q2 extends Q { w Integer }
type Y extends X, Q2 { id String primary }`, []string{`"C"`}},
		{"a re-declaration below a judged pair", `
abstract type C extends P, Q { y Integer }
abstract type T extends C {
	! "m" x == 2
}
abstract type P2 extends P { w Integer }
type U extends T, P2 { id String primary }`, []string{`"C"`, `"U"`}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			res := loadStringErr(t, head+row.body)
			var got []string
			for i := range res.Issues() {
				if i.Code() != diag.E_INVARIANT_CONFLICT {
					t.Errorf("unexpected %s: %s", i.Code(), i.Message())
					continue
				}
				got = append(got, i.Message())
			}
			if len(got) != len(row.where) {
				t.Fatalf("got %d conflicts %q, want one on each of %v", len(got), got, row.where)
			}
			for k, where := range row.where {
				if want := "type " + where + " inherits"; len(got[k]) < len(want) || got[k][:len(want)] != want {
					t.Errorf("conflict %d: %q, want it on %s", k, got[k], where)
				}
			}
		})
	}
}

func TestInvariant_ALiteralsSignDecidesWhetherTwoDefinitionsConflict(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		one, other string
		conflicts  int
	}{
		{"f / 0.0 > 0.0", "f / -0.0 > 0.0", 1},
		{"n > -1", "n > -(1)", 1},
		{"n > -1", "n > - 1", 0},
	} {
		const members = "{\n\tf Float\n\tn Integer\n\t! \"m\" "
		res := issuesOf(t, "abstract type P "+members+row.one+"\n}\nabstract type Q "+members+row.other+"\n}\ntype T extends P, Q {\n\tid String primary\n}\n")
		var want map[diag.Code]int
		if row.conflicts > 0 {
			want = map[diag.Code]int{diag.E_INVARIANT_CONFLICT: row.conflicts}
		}
		wantCounts(t, res, want)
	}
}
