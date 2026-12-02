package schema_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
)

const target = "type T {\n    id String primary\n}\n"

// A definition of unknown type withholds a merge verdict only when its unknown
// part decides it. A part every resolution leaves apart, such as another kind,
// a bound, a key status or a multiplicity, decides the verdict, and the
// conflict is reported beside the unknown type's own issue.
func TestLoad_AnUnknownPartWithholdsOnlyTheVerdictItDecides(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		body string
		want map[diag.Code]int
	}{
		"a List of an unknown element against an Integer": {
			body: "abstract type P {\n    x Integer\n}\n" +
				"type C extends P {\n    id String primary\n    x List<Nope>\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"an Integer against a List of an unknown element": {
			body: "abstract type P {\n    x List<Nope>\n}\n" +
				"type C extends P {\n    id String primary\n    x Integer\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"List bounds no element could reconcile": {
			body: "abstract type P {\n    x List<String>[10, _]\n}\n" +
				"type C extends P {\n    id String primary\n    x List<Nope>[0, 5]\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"a nested List of another kind": {
			body: "abstract type P {\n    x List<List<Nope>>\n}\n" +
				"type C extends P {\n    id String primary\n    x List<String>\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"an unknown type made optional where it was required": {
			body: "abstract type P {\n    x Nope required\n}\n" +
				"type C extends P {\n    id String primary\n    x Nope\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 2, diag.E_PROPERTY_CONFLICT: 1},
		},
		"an unknown type against another kind in two parents": {
			body: "abstract type A {\n    x List<Nope>\n}\nabstract type B {\n    x Integer\n}\n" +
				"type C extends A, B {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"an unknown type against another kind in two parents, the other order": {
			body: "abstract type A {\n    x List<Nope>\n}\nabstract type B {\n    x Integer\n}\n" +
				"type C extends B, A {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"two unknown elements whose bounds no element could reconcile": {
			body: "abstract type A {\n    x List<Nope>[0, 5]\n}\nabstract type B {\n    x List<Nope>[10, _]\n}\n" +
				"type C extends A, B {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 2, diag.E_PROPERTY_CONFLICT: 1},
		},
		"an unknown target against another multiplicity": {
			body: target + "abstract type P {\n    --> R (many) T\n}\n" +
				"type C extends P {\n    id String primary\n    --> R (one) Nope\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_RELATION_COLLISION: 1},
		},
		"an unknown target against another multiplicity in two parents": {
			body: target + "abstract type A {\n    --> R (one) Nope\n}\nabstract type B {\n    --> R (many) T\n}\n" +
				"type C extends A, B {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_RELATION_COLLISION: 1},
		},
		"an edge property of unknown type made optional where it was required": {
			body: target + "abstract type P {\n    --> R (one) T { w Integer required }\n}\n" +
				"type C extends P {\n    id String primary\n    --> R (one) T { w Nope }\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_RELATION_COLLISION: 1},
		},
		"an unknown type that is a key where the other is not": {
			body: "abstract type P {\n    x Integer\n}\n" +
				"type C extends P {\n    id String primary\n    x Nope primary\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"two unknown elements apart, beside a decided definition": {
			body: "abstract type A {\n    x List<Nope>[1, 5]\n}\nabstract type B {\n    x List<Nope>[10, _]\n}\n" +
				"abstract type D {\n    x List<String>\n}\n" +
				"type C extends D, A, B {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 2, diag.E_PROPERTY_CONFLICT: 1},
		},
		"two unknown elements apart, beside a decided definition, the other order": {
			body: "abstract type A {\n    x List<Nope>[1, 5]\n}\nabstract type B {\n    x List<Nope>[10, _]\n}\n" +
				"abstract type D {\n    x List<String>\n}\n" +
				"type C extends A, B, D {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 2, diag.E_PROPERTY_CONFLICT: 1},
		},
		"an unknown target against another multiplicity of one optionality": {
			body: target + "abstract type P {\n    --> R (one:many) T\n}\n" +
				"type C extends P {\n    id String primary\n    --> R (one) Nope\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_RELATION_COLLISION: 1},
		},
		"an unknown target against another optionality of one multiplicity": {
			body: target + "abstract type P {\n    --> R (_:one) T\n}\n" +
				"type C extends P {\n    id String primary\n    --> R (one) Nope\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_RELATION_COLLISION: 1},
		},
		"an unknown target that could equal two rival groups": {
			body: target + "type U {\n    id String primary\n}\ntype V {\n    id String primary\n}\n" +
				"abstract type A {\n    --> R (one) T\n}\nabstract type D {\n    --> R (one) U\n}\n" +
				"abstract type E {\n    --> R (one) V\n}\nabstract type X {\n    --> R (one) Nope\n}\n" +
				"type C extends A, D, E, X {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_RELATION_COLLISION: 2},
		},
		"an unknown target that could equal two rival groups, one with an edge property": {
			body: target + "type U {\n    id String primary\n}\ntype V {\n    id String primary\n}\n" +
				"abstract type A {\n    --> R (one) T { w Integer }\n}\nabstract type D {\n    --> R (one) U\n}\n" +
				"abstract type E {\n    --> R (one) V\n}\nabstract type X {\n    --> R (one) Nope\n}\n" +
				"type C extends A, D, E, X {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_RELATION_COLLISION: 2},
		},
		"an edge property of another kind, of unknown element": {
			body: target + "abstract type P {\n    --> R (one) T { w Integer }\n}\n" +
				"type C extends P {\n    id String primary\n    --> R (one) T { w List<Nope> }\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_INVALID_EDGE_PROPERTY_TYPE: 1, diag.E_RELATION_COLLISION: 1},
		},
		"a known pair apart beside an unknown type, read by an invariant": {
			body: "abstract type A {\n    x String\n}\nabstract type B {\n    x Integer\n}\nabstract type D {\n    x Nope\n}\n" +
				"type C extends A, B, D {\n    id String primary\n    ! \"k\" x + 1 > 0\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"withheld: an unknown type that could narrow": {
			body: "abstract type P {\n    x Integer[0, 5]\n}\n" +
				"type C extends P {\n    id String primary\n    x Nope\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1},
		},
		"withheld: an unknown element whose bounds narrow": {
			body: "abstract type P {\n    x List<String>[0, 10]\n}\n" +
				"type C extends P {\n    id String primary\n    x List<Nope>[1, 5]\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1},
		},
		"withheld: an unknown type beside a parent it could narrow": {
			body: "abstract type A {\n    x Nope\n}\nabstract type B {\n    x Integer\n}\n" +
				"type C extends A, B {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1},
		},
		"withheld: an edge property of unknown type": {
			body: target + "abstract type P {\n    --> R (one) T { w Integer required }\n}\n" +
				"type C extends P {\n    id String primary\n    --> R (one) T { w Nope required }\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1},
		},
		"withheld: an unknown target of one multiplicity": {
			body: target + "abstract type P {\n    --> R (one) T\n}\n" +
				"type C extends P {\n    id String primary\n    --> R (one) Nope\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1},
		},
		"withheld: an unknown target in two parents, in either order": {
			body: target + "abstract type A {\n    --> R (one) Nope\n}\nabstract type B {\n    --> R (one) T\n}\n" +
				"abstract type D {\n    --> R (one) T\n}\n" +
				"type C extends D, A, B {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1},
		},
		"a known pair beside an unknown target": {
			body: target + "type U {\n    id String primary\n}\n" +
				"abstract type A {\n    --> R (one) Nope\n}\nabstract type B {\n    --> R (one) T\n}\n" +
				"abstract type D {\n    --> R (one) U\n}\n" +
				"type C extends A, B, D {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_RELATION_COLLISION: 1},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte("schema \"main\"\n" + tt.body)})
			wantCounts(t, res, tt.want)
		})
	}
}

// A collision beside an undecided definition names the first decided one and
// that undecided one, whose edge-property set differs, in either order of the
// extends clause; a conflict beside a refused argument names a pair neither of
// which could narrow the other.
func TestLoad_AVerdictBesideAnUndecidedDefinitionNamesACertainPair(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		body string
		code diag.Code
		pair [2]string
	}{
		"an unknown target beside another edge-property set": {
			body: target + "abstract type A {\n    --> R (one) Nope\n}\nabstract type B {\n    --> R (one) T { w Integer }\n}\n" +
				"type C extends %s {\n    id String primary\n}\n",
			code: diag.E_RELATION_COLLISION,
			pair: [2]string{"B", "A"},
		},
		"a refused bound beside a definition of another kind": {
			body: "abstract type A {\n    x Integer[9223372036854775808, 2]\n}\nabstract type B {\n    x Integer[0, 3]\n}\n" +
				"abstract type K {\n    x String\n}\ntype C extends %s, K {\n    id String primary\n}\n",
			code: diag.E_PROPERTY_CONFLICT,
			pair: [2]string{"B", "K"},
		},
	}
	for name, tt := range tests {
		for _, order := range []string{"A, B", "B, A"} {
			t.Run(name+", extends "+order, func(t *testing.T) {
				t.Parallel()
				res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte("schema \"main\"\n" + fmt.Sprintf(tt.body, order))})
				issue, ok := firstIssue(res, tt.code)
				if !ok {
					t.Fatalf("no %s", tt.code)
				}
				if want := "from " + tt.pair[0] + " and " + tt.pair[1]; !strings.Contains(issue.Message(), want) {
					t.Errorf("message = %q, want it to name %q", issue.Message(), want)
				}
			})
		}
	}
}
