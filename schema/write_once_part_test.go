package schema_test

import (
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/diag"
)

// An inherited @writeOnce is refused at each part type it enters through a
// direct supertype that is not a part: a part type that inherits it from a part
// supertype alone inherits the fault and the fix, so it draws nothing. The count
// does not depend on the order of an extends clause.
func TestLoad_AnInheritedWriteOnceIsRefusedOnceOnAPartChain(t *testing.T) {
	t.Parallel()
	const head = "schema \"main\"\nabstract type Base {\n    seen Timestamp @writeOnce\n}\n"
	rows := []struct {
		name, body string
		lines      []int // the lines of the part types that draw it
	}{
		{"a chain of three part types", `part type P1 extends Base { id String primary }
part type P2 extends P1 { n Integer }
part type P3 extends P2 { m Integer }`, []int{5}},
		{"a part type that declares it, and one below", `part type P1 {
    id String primary
    seen Timestamp @writeOnce
}
part type P2 extends P1 { n Integer }`, []int{7}}, // at the declaration alone
		{"a diamond of a part type and the abstract type", `abstract type Mid extends Base { k Integer }
part type P1 extends Base { id String primary }
part type P2 extends P1, Mid { n Integer }`, []int{6, 7}}, // Mid carries it into P2 past P1's fix
		{"a second mixin after a part type", `abstract type M2 { seen Timestamp @writeOnce }
part type P1 extends Base { id String primary }
part type P2 extends P1, M2 { n Integer }`, []int{6, 7}},
		{"a second mixin before a part type", `abstract type M2 { seen Timestamp @writeOnce }
part type P1 extends Base { id String primary }
part type P2 extends M2, P1 { n Integer }`, []int{6, 7}},
		{"a part type below an abstract chain", `abstract type Mid extends Base { k Integer }
part type P1 extends Mid { id String primary }
part type P2 { id String primary }`, []int{6}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			res := loadStringErr(t, head+row.body+"\n")
			var lines []int
			for i := range res.Issues() {
				if i.Code() == diag.E_INVALID_ANNOTATION_TARGET && i.Span().Start.Line != 3 {
					lines = append(lines, i.Span().Start.Line)
				}
			}
			if !slices.Equal(lines, row.lines) {
				t.Errorf("refused on lines %v, want %v; issues %v", lines, row.lines, res)
			}
		})
	}
}
