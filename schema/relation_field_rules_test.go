package schema_test

import (
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
)

// A relation rule that reports once where a member first reaches a type
// compares the member's field, never the record the merge kept, so the verdict
// does not depend on the order of an extends clause.
func TestLoad_ARelationReportedAboveIsNotRepeatedInAnyExtendsOrder(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		body func(clause string) string
		want map[diag.Code]int
	}{
		"an association and a composition a supertype already carries": {
			body: func(clause string) string {
				return "type Z {\n    id String primary\n}\npart type P {\n    k String\n}\n" +
					"abstract type A {\n    --> R (one) Z\n}\nabstract type C {\n    *-> R (one) P\n}\n" +
					"abstract type S1 extends A, C {\n}\nabstract type S2 {\n    --> R (one) Z\n}\n" +
					"type T extends " + clause + " {\n    id String primary\n}\n"
			},
			want: map[diag.Code]int{diag.E_RELATION_COLLISION: 1},
		},
		"an association a part ancestor already carries": {
			body: func(clause string) string {
				return "type Z {\n    id String primary\n}\n" +
					"abstract type A1 {\n    --> R (one) Z\n}\npart type P1 extends A1 {\n    k String\n}\n" +
					"abstract type A2 {\n    --> R (one) Z\n}\npart type P2 extends " + clause + " {\n}\n"
			},
			want: map[diag.Code]int{diag.E_INVALID_ASSOCIATION_TARGET: 1},
		},
	}
	clauses := map[string][2]string{
		"an association and a composition a supertype already carries": {"S2, S1", "S1, S2"},
		"an association a part ancestor already carries":               {"A2, P1", "P1, A2"},
	}
	for name, tt := range tests {
		for _, clause := range clauses[name] {
			t.Run(name+" extends "+clause, func(t *testing.T) {
				t.Parallel()
				wantCounts(t, loadStringErr(t, "schema \"main\"\n"+tt.body(clause)), tt.want)
			})
		}
	}
}

// A composition whose target is not a part type is refused, and is no link of a
// composition cycle: it holds no child, so it makes no instance infinite.
func TestLoad_ARefusedCompositionTargetFormsNoCycle(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"a concrete type composing itself":  "type A {\n    id String primary\n    *-> SELF (one) A\n}\n",
		"an abstract type composing itself": "abstract type B {\n    *-> SELF (one) B\n}\n",
		"two concrete types composing each other": "type A {\n    id String primary\n    *-> B_SLOT (one) B\n}\n" +
			"type B {\n    id String primary\n    *-> A_SLOT (one) A\n}\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := loadStringErr(t, "schema \"main\"\n"+body)
			want := strings.Count(body, "*->")
			wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_COMPOSITION_TARGET: want})
		})
	}
}

// A relation target refusal names an imported target as the importing schema
// writes it.
func TestLoad_ARelationTargetRefusalNamesAnImportedTypeByItsAlias(t *testing.T) {
	t.Parallel()
	dep := "schema \"dep\"\ntype C {\n    id String primary\n}\npart type P {\n    k String\n}\nabstract type Ab {\n    x String\n}\n"
	main := "schema \"main\"\nimport \"./dep\" as d\ntype T {\n    id String primary\n" +
		"    --> TO_PART (one) d.P\n    --> TO_ABSTRACT (one) d.Ab\n    *-> HOLDS (one) d.C\n}\n"
	res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte(main), "dep.yammm": []byte(dep)})
	want := map[string]bool{
		`association "TO_PART" in type "T" cannot target part type "d.P"`:                                                        true,
		`association "TO_ABSTRACT" in type "T" cannot target abstract type "d.Ab" (associations must reference a concrete type)`: true,
		`composition "HOLDS" in type "T" must reference a part type, but "d.C" is not a part`:                                    true,
	}
	for issue := range res.Issues() {
		if !want[issue.Message()] {
			t.Errorf("unexpected issue %s: %s", issue.Code(), issue.Message())
		}
		delete(want, issue.Message())
	}
	for msg := range want {
		t.Errorf("missing %q", msg)
	}
}
