package schema_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
)

// An inherited conflict is reported once, at the type where it forms. A
// descendant that does not re-declare the member, and inherits no definition
// its direct supertype did not already fail on, draws nothing; one that adds a
// rival definition judges the member again, in any order of its extends clause.
func TestLoad_AnInheritedConflictIsReportedWhereItForms(t *testing.T) {
	t.Parallel()
	const mixins = "abstract type A {\n    p Integer[0, 5]\n    --> R (one) T\n}\n" +
		"abstract type B {\n    p Integer[10, 20]\n    --> R (many) T\n}\n" + target
	tests := map[string]struct {
		body string
		want map[diag.Code]int
		at   []string
	}{
		"a chain below the type that formed it": {
			body: mixins + "abstract type M extends A, B {\n}\nabstract type N extends M {\n}\n" +
				"type O extends N {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_PROPERTY_CONFLICT: 1, diag.E_RELATION_COLLISION: 1},
			at:   []string{"M", "M"},
		},
		"a descendant that reaches it through two supertypes": {
			body: mixins + "abstract type M extends A, B {\n}\nabstract type N extends M {\n}\n" +
				"type O extends M, N {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_PROPERTY_CONFLICT: 1, diag.E_RELATION_COLLISION: 1},
			at:   []string{"M", "M"},
		},
		"a descendant that adds a rival": {
			body: mixins + "abstract type Z {\n    p String\n    --> R (one) Z2\n}\ntype Z2 {\n    id String primary\n}\n" +
				"abstract type M extends A, B {\n}\ntype N extends M, Z {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_PROPERTY_CONFLICT: 2, diag.E_RELATION_COLLISION: 3},
			at:   []string{"M", "M", "N", "N", "N"},
		},
		"a descendant that adds a rival, the other order": {
			body: mixins + "abstract type Z {\n    p String\n    --> R (one) Z2\n}\ntype Z2 {\n    id String primary\n}\n" +
				"abstract type M extends A, B {\n}\ntype N extends Z, M {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_PROPERTY_CONFLICT: 2, diag.E_RELATION_COLLISION: 3},
			at:   []string{"M", "M", "N", "N", "N"},
		},
		"an own declaration that does not narrow, then a descendant": {
			body: "abstract type A {\n    p Integer[0, 5]\n}\nabstract type M extends A {\n    p Integer[10, 20]\n}\n" +
				"type N extends M {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"an own relation that collides, then a descendant": {
			body: target + "abstract type A {\n    --> R (one) T\n}\nabstract type M extends A {\n    --> R (many) T\n}\n" +
				"type N extends M {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_RELATION_COLLISION: 1},
			at:   []string{"M"},
		},
		"an unresolved target, then a chain": {
			body: target + "abstract type A {\n    --> R (one) Nope\n}\nabstract type B {\n    --> R (many) T\n}\n" +
				"abstract type M extends A, B {\n}\nabstract type N extends M {\n}\ntype O extends N {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_RELATION_COLLISION: 1},
			at:   []string{"M"},
		},
		"an own declaration of unknown type over two kinds, then two subtypes": {
			body: "abstract type A {\n    p Integer\n}\nabstract type B {\n    p String\n}\n" +
				"abstract type M extends A, B {\n    p Nope\n}\ntype N1 extends M {\n    id String primary\n}\n" +
				"type N2 extends M {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"an own declaration of unknown type over List lengths that share none": {
			body: "abstract type A {\n    p List<String>[1, 2]\n}\nabstract type B {\n    p List<String>[5, 6]\n}\n" +
				"type M extends A, B {\n    id String primary\n    p Nope\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"an own declaration of unknown type below the type that formed it": {
			body: "abstract type A {\n    p Integer\n}\nabstract type B {\n    p String\n}\n" +
				"abstract type X extends A, B {\n}\ntype M extends X {\n    id String primary\n    p Nope\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_PROPERTY_CONFLICT: 1},
			at:   []string{"X"},
		},
		"own declarations of unknown type at two levels, then a new rival": {
			body: "abstract type A {\n    p Integer\n}\nabstract type B {\n    p String\n}\n" +
				"abstract type X extends A, B {\n    p Nope\n}\nabstract type Y {\n    p Boolean\n}\n" +
				"type M extends X, Y {\n    id String primary\n    p Nope\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 2, diag.E_PROPERTY_CONFLICT: 2},
			at:   []string{"M", "X"},
		},
		"an own declaration of unknown type over String lengths that share none": {
			body: "abstract type A {\n    x String[1, 5]\n}\nabstract type B {\n    x String[10, 20]\n}\n" +
				"type M extends A, B {\n    id String primary\n    x Nope\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"an own declaration of unknown type over Integer ranges that share none": {
			body: "abstract type A {\n    x Integer[1, 5]\n}\nabstract type B {\n    x Integer[10, 20]\n}\n" +
				"type M extends A, B {\n    id String primary\n    x Nope\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"an own declaration of unknown type over Integer ranges that share none, the higher first": {
			body: "abstract type A {\n    x Integer[10, 20]\n}\nabstract type B {\n    x Integer[1, 5]\n}\n" +
				"type M extends A, B {\n    id String primary\n    x Nope\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"an own declaration of unknown type over Lists of two element kinds": {
			body: "abstract type A {\n    x List<String>\n}\nabstract type B {\n    x List<Integer>\n}\n" +
				"type M extends A, B {\n    id String primary\n    x Nope\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"an own declaration of unknown type over Float ranges that share none": {
			body: "abstract type A {\n    x Float[0.5, 1.5]\n}\nabstract type B {\n    x Float[2.5, 3.5]\n}\n" +
				"type M extends A, B {\n    id String primary\n    x Nope\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"an own declaration of unknown type over Enum sets that share none": {
			body: "abstract type A {\n    x Enum[\"a\", \"b\"]\n}\nabstract type B {\n    x Enum[\"c\", \"d\"]\n}\n" +
				"type M extends A, B {\n    id String primary\n    x Nope\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"an own declaration of unknown type over two Vector dimensions": {
			body: "abstract type A {\n    x Vector[3]\n}\nabstract type B {\n    x Vector[4]\n}\n" +
				"type M extends A, B {\n    id String primary\n    x Nope\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1, diag.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"withheld: an own declaration of unknown type over Integer ranges that share a value": {
			body: "abstract type A {\n    x Integer[1, 5]\n}\nabstract type B {\n    x Integer[5, 20]\n}\n" +
				"type M extends A, B {\n    id String primary\n    x Nope\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1},
		},
		"withheld: an own declaration of unknown type over Enum sets that share a value": {
			body: "abstract type A {\n    x Enum[\"a\", \"b\"]\n}\nabstract type B {\n    x Enum[\"b\", \"c\"]\n}\n" +
				"type M extends A, B {\n    id String primary\n    x Nope\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1},
		},
		"withheld: an own declaration of unknown type over two equal inverted Lists": {
			body: "abstract type A {\n    x List<String>[5, 2]\n}\nabstract type B {\n    x List<String>[5, 2]\n}\n" +
				"type M extends A, B {\n    id String primary\n    x Nope\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 2, diag.E_UNKNOWN_TYPE: 1},
		},
		"withheld: an own declaration of unknown type over an inverted List": {
			body: "abstract type A {\n    x List<String>[5, 2]\n}\nabstract type B {\n    x List<String>[3, 4]\n}\n" +
				"type M extends A, B {\n    id String primary\n    x Nope\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_UNKNOWN_TYPE: 1},
		},
		"an own refused argument over Integer ranges that share none, then a subtype": {
			body: "abstract type A {\n    x Integer[1, 5]\n}\nabstract type B {\n    x Integer[10, 20]\n}\n" +
				"abstract type M extends A, B {\n    x Integer[99999999999999999999, _]\n}\ntype C extends M {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"an own refused argument over List lengths that share none, on an annotated definition": {
			body: "abstract type A {\n    x List<Integer>[1, 2] @writeOnce\n}\nabstract type B {\n    x List<Integer>[5, 6]\n}\n" +
				"type M extends A, B {\n    id String primary\n    x List<Integer>[99999999999999999999, 99999999999999999999]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 2, diag.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"an own declaration of unknown type over a definition that lost an argument, apart by the bound it kept": {
			body: "abstract type A {\n    x Integer[99999999999999999999, 5]\n}\nabstract type B {\n    x Integer[10, 20]\n}\n" +
				"type M extends A, B {\n    id String primary\n    x Nope\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_UNKNOWN_TYPE: 1, diag.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"withheld: an own declaration of unknown type over a definition that lost an argument, sharing values by the bound it kept": {
			body: "abstract type A {\n    x Integer[99999999999999999999, 15]\n}\nabstract type B {\n    x Integer[10, 20]\n}\n" +
				"type M extends A, B {\n    id String primary\n    x Nope\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_UNKNOWN_TYPE: 1},
		},
		"withheld: an own declaration of unknown type over Enums, one that lost a value": {
			body: "abstract type A {\n    x Enum[\"a\", \"b\", \"b\"]\n}\nabstract type B {\n    x Enum[\"c\", \"d\"]\n}\n" +
				"type M extends A, B {\n    id String primary\n    x Nope\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_UNKNOWN_TYPE: 1},
		},
		"an own declaration of unknown type over Lists of disjoint Enums, one with a length refused": {
			body: "abstract type A {\n    x List<Enum[\"a\", \"b\"]>[99999999999999999999, _]\n}\nabstract type B {\n    x List<Enum[\"c\", \"d\"]>\n}\n" +
				"type M extends A, B {\n    id String primary\n    x Nope\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_UNKNOWN_TYPE: 1, diag.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"an own declaration of unknown type over Lists of two Vector dimensions, one with a length refused": {
			body: "abstract type A {\n    x List<Vector[3]>[99999999999999999999, _]\n}\nabstract type B {\n    x List<Vector[4]>\n}\n" +
				"type M extends B, A {\n    id String primary\n    x Nope\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_UNKNOWN_TYPE: 1, diag.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"withheld: an own declaration of unknown type over Vectors, one whose dimension was refused": {
			body: "abstract type A {\n    x Vector[0]\n}\nabstract type B {\n    x Vector[3]\n}\n" +
				"type M extends A, B {\n    id String primary\n    x Nope\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_UNKNOWN_TYPE: 1},
		},
		"an own declaration of unknown type over a definition that lost an argument, and another kind": {
			body: "abstract type A {\n    x Integer[99999999999999999999, 5]\n}\nabstract type B {\n    x String\n}\n" +
				"type M extends A, B {\n    id String primary\n    x Nope\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_UNKNOWN_TYPE: 1, diag.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"withheld: an own declaration of unknown type that could narrow both, then two subtypes": {
			body: "abstract type A {\n    p Integer[0, 10]\n}\nabstract type B {\n    p Integer[5, 20]\n}\n" +
				"abstract type M extends A, B {\n    p Nope\n}\ntype N1 extends M {\n    id String primary\n}\n" +
				"type N2 extends M {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1},
		},
		"withheld: an own declaration of unknown type over List lengths that overlap": {
			body: "abstract type A {\n    p List<String>[1, 5]\n}\nabstract type B {\n    p List<String>[3, 8]\n}\n" +
				"type M extends A, B {\n    id String primary\n    p List<Nope>[3, 5]\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1},
		},
		"a descendant that re-declares a relation as a twin of a failed one": {
			body: mixins + "abstract type M extends A, B {\n}\n" +
				"type N extends M {\n    id String primary\n    --> R (one) T\n}\n",
			want: map[diag.Code]int{diag.E_PROPERTY_CONFLICT: 1, diag.E_RELATION_COLLISION: 2},
			at:   []string{"M", "M", "N"},
		},
		"a descendant that re-declares the member reports its own verdict": {
			body: mixins + "abstract type M extends A, B {\n}\n" +
				"type N extends M {\n    id String primary\n    p Integer[30, 40]\n}\n",
			want: map[diag.Code]int{diag.E_PROPERTY_CONFLICT: 2, diag.E_RELATION_COLLISION: 1},
			at:   []string{"M", "M", "N"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte("schema \"main\"\n" + tt.body)})
			wantCounts(t, res, tt.want)
			var at []string
			for issue := range res.Issues() {
				if c := issue.Code(); c == diag.E_PROPERTY_CONFLICT || c == diag.E_RELATION_COLLISION {
					at = append(at, typeNamed(issue.Message()))
				}
			}
			slices.Sort(at)
			if !slices.Equal(at, tt.at) {
				t.Errorf("issues at types %v, want %v", at, tt.at)
			}
		})
	}
}

// A definition a type reaches below a conflict forms no new one when it is
// undecided against every other, or a twin of one the supertype already failed
// on; one that could not equal a definition it meets judges the field again.
func TestLoad_ADefinitionReachedBelowAConflictFormsOnlyANewOne(t *testing.T) {
	t.Parallel()
	const targets = target + "type U {\n    id String primary\n}\ntype V {\n    id String primary\n}\n" +
		"abstract type A {\n    x Integer[0, 5]\n    --> R (one) T\n}\n" +
		"abstract type B {\n    x Integer[3, 10]\n    --> R (one) U\n}\n" +
		"abstract type C extends A, B {\n}\n"
	tests := map[string]struct {
		f    string
		want map[diag.Code]int
		at   []string
		// atD is the pair D's property conflict names, in either order: the
		// pair that first meets at D, never the one C already reported.
		atD [2]string
	}{
		"an undecided property": {
			f:    "    x Nope\n",
			want: map[diag.Code]int{diag.E_PROPERTY_CONFLICT: 1, diag.E_RELATION_COLLISION: 1, diag.E_UNKNOWN_TYPE: 1},
			at:   []string{"C", "C"},
		},
		"an undecided relation": {
			f:    "    --> R (one) Nope\n",
			want: map[diag.Code]int{diag.E_PROPERTY_CONFLICT: 1, diag.E_RELATION_COLLISION: 1, diag.E_UNKNOWN_TYPE: 1},
			at:   []string{"C", "C"},
		},
		"twins of the definitions that conflict": {
			f:    "    x Integer[0, 5]\n    --> R (one) T\n",
			want: map[diag.Code]int{diag.E_PROPERTY_CONFLICT: 1, diag.E_RELATION_COLLISION: 1},
			at:   []string{"C", "C"},
		},
		"a new rival": {
			f:    "    x Integer[20, 30]\n    --> R (one) V\n",
			want: map[diag.Code]int{diag.E_PROPERTY_CONFLICT: 2, diag.E_RELATION_COLLISION: 3},
			at:   []string{"C", "C", "D", "D", "D"},
			atD:  [2]string{"A", "F"},
		},
	}
	for name, tt := range tests {
		for _, order := range []string{"C, F", "F, C"} {
			t.Run(name+", extends "+order, func(t *testing.T) {
				t.Parallel()
				body := "schema \"main\"\n" + targets + "abstract type F {\n" + tt.f + "}\n" +
					"type D extends " + order + " {\n    id String primary\n}\n"
				res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte(body)})
				wantCounts(t, res, tt.want)
				var at []string
				for issue := range res.Issues() {
					c := issue.Code()
					if c == diag.E_PROPERTY_CONFLICT || c == diag.E_RELATION_COLLISION {
						at = append(at, typeNamed(issue.Message()))
					}
					if c == diag.E_PROPERTY_CONFLICT && typeNamed(issue.Message()) == "D" {
						a, f := tt.atD[0], tt.atD[1]
						if !strings.Contains(issue.Message(), "from "+a+" and "+f) && !strings.Contains(issue.Message(), "from "+f+" and "+a) {
							t.Errorf("D's conflict = %q, want it to name %s and %s", issue.Message(), a, f)
						}
					}
				}
				slices.Sort(at)
				if !slices.Equal(at, tt.at) {
					t.Errorf("issues at types %v, want %v", at, tt.at)
				}
			})
		}
	}
}

// typeNamed returns the type a merge message names first: the text between
// its first pair of double quotes.
func typeNamed(message string) string {
	var name []rune
	open := false
	for _, r := range message {
		switch {
		case r == '"' && open:
			return string(name)
		case r == '"':
			open = true
		case open:
			name = append(name, r)
		}
	}
	return ""
}

// A relation a type reaches through several ancestors is one member of it.
func TestLoad_ARelationReachedThroughSeveralAncestorsIsOneMember(t *testing.T) {
	t.Parallel()
	s := mustLoad(t, "schema \"main\"\n"+target+"abstract type A {\n    --> R (one) T\n    *-> P (one) Q\n}\n"+
		"part type Q {\n    id String primary\n}\nabstract type M extends A {\n}\nabstract type N extends A {\n}\n"+
		"type C extends M, N {\n    id String primary\n}\n")
	c, _ := s.Type("C")
	if n := len(slices.Collect(c.AllAssociations())); n != 1 {
		t.Errorf("C holds %d associations, want 1", n)
	}
	if n := len(slices.Collect(c.AllCompositions())); n != 1 {
		t.Errorf("C holds %d compositions, want 1", n)
	}
}
