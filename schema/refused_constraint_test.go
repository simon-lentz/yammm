package schema_test

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
)

const (
	tooBig      = "9223372036854775808"
	edgeTarget  = "type B {\n    id String primary\n}\n"
	parentOwner = "type P {\n    id String primary\n"
	// edgeKinds declares one edge property three ways: M1 and M3 of one kind,
	// M3 with a bound refused, and M2 of another kind.
	edgeKinds = "abstract type M1 {\n    --> LINK (one) B { w Integer[0, 3] }\n}\n" +
		"abstract type M2 {\n    --> LINK (one) B { w String }\n}\n" +
		"abstract type M3 {\n    --> LINK (one) B { w Integer[" + tooBig + ", 5] }\n}\n"
	// edgeBridge declares one edge property four ways: M1 of one kind, M6 and
	// M7 of another and apart, and M5 of M6's kind with a bound refused.
	edgeBridge = "abstract type M1 {\n    --> LINK (one) B { w Integer[0, 3] }\n}\n" +
		"abstract type M5 {\n    --> LINK (one) B { w String[99999999999999999999, 3] }\n}\n" +
		"abstract type M6 {\n    --> LINK (one) B { w String[1, 2] }\n}\n" +
		"abstract type M7 {\n    --> LINK (one) B { w String[3, 4] }\n}\n"
	// edgeChain declares three definitions that each lost an argument: N1 could
	// equal N2 and N2 could equal N3, but N1 and N3 differ in v, which neither
	// refused. None could equal M1 of edgeBridge.
	edgeChain = "abstract type N1 {\n    --> LINK (one) B { w String[99999999999999999999, 1]  v Integer[0, 3]  z Integer[0, 1] }\n}\n" +
		"abstract type N2 {\n    --> LINK (one) B { w String[99999999999999999999, 1]  v Integer[" + tooBig + ", 5]  z Integer[0, 1] }\n}\n" +
		"abstract type N3 {\n    --> LINK (one) B { w String[1, 2]  v Integer[0, 5]  z Integer[" + tooBig + ", 1] }\n}\n"
	// edgeOtherKind declares Q, whose w is an Integer with a bound refused, so it
	// could equal none of edgeChain's definitions.
	edgeOtherKind = "abstract type Q {\n    --> LINK (one) B { w Integer[" + tooBig + ", 1]  v Integer[0, 3]  z Integer[0, 1] }\n}\n"
)

// A constraint whose argument the parser refused keeps its kind. Against a
// definition of the same kind its inheritance verdict is withheld, since the
// argument its author wrote could make the two agree; against any other
// definition, and under every rule that reads the kind, it is judged.
func TestLoad_ARefusedArgumentWithholdsOnlyTheVerdictItDecides(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		body string
		want map[diag.Code]int
	}{
		"an Integer bound past the range, on the subtype": {
			body: "abstract type P {\n    n Integer[0, 5]\n}\n" +
				"type C extends P {\n    id String primary\n    n Integer[" + tooBig + ", 3]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"an Integer bound past the range, on the supertype": {
			body: parentOwner + "    n Integer[0, " + tooBig + "]\n}\n" +
				"type C extends P {\n    n Integer[0, 5]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"a pattern that does not compile, on the subtype": {
			body: "abstract type P {\n    s Pattern[\"a\"]\n}\n" +
				"type C extends P {\n    id String primary\n    s Pattern[\"(\"]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"a pattern that does not compile, in the first of two parents": {
			body: "abstract type M1 {\n    s Pattern[\"(\"]\n}\nabstract type M2 {\n    s Pattern[\"a\"]\n}\n" +
				"type C extends M1, M2 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"a pattern that does not compile, in the second of two parents": {
			body: "abstract type M1 {\n    s Pattern[\"(\"]\n}\nabstract type M2 {\n    s Pattern[\"a\"]\n}\n" +
				"type C extends M2, M1 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"a List whose element lost a bound, on the subtype": {
			body: "abstract type P {\n    l List<Integer>\n}\n" +
				"type C extends P {\n    id String primary\n    l List<Integer[" + tooBig + ", 3]>\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"a List whose element lost a bound, beside a parent whose element it does not narrow": {
			body: "abstract type A {\n    xs List<Integer[" + tooBig + ", 5]>\n}\nabstract type B {\n    xs List<Integer[10, 20]>\n}\n" +
				"type C extends A, B {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"a datatype that lost a bound, named by the subtype": {
			body: "type Big = Integer[0, " + tooBig + "]\nabstract type P {\n    n Integer[0, 5]\n}\n" +
				"type C extends P {\n    id String primary\n    n Big\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"a datatype that lost a bound, as a List element": {
			body: "type Big = Integer[0, " + tooBig + "]\nabstract type P {\n    l List<Integer[0, 5]>\n}\n" +
				"type C extends P {\n    id String primary\n    l List<Big>\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"an edge property that lost a bound": {
			body: edgeTarget + parentOwner + "    --> LINK (one) B {\n        w Integer[0, 5]\n    }\n}\n" +
				"type C extends P {\n    --> LINK (one) B {\n        w Integer[0, " + tooBig + "]\n    }\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"an Integer max past the range": {
			body: "abstract type P {\n    x Integer[0, 5]\n}\n" +
				"type C extends P {\n    id String primary\n    x Integer[1, 99999999999999999999]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"a Float min past the range": {
			body: "abstract type P {\n    x Float[0.0, 5.0]\n}\n" +
				"type C extends P {\n    id String primary\n    x Float[1.0e999, 3.0]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"a Float max past the range": {
			body: "abstract type P {\n    x Float[0.0, 5.0]\n}\n" +
				"type C extends P {\n    id String primary\n    x Float[1.0, 1.0e999]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"a String length min past the range": {
			body: "abstract type P {\n    x String[1, 5]\n}\n" +
				"type C extends P {\n    id String primary\n    x String[99999999999999999999, 3]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"a String length max past the range": {
			body: "abstract type P {\n    x String[1, 5]\n}\n" +
				"type C extends P {\n    id String primary\n    x String[2, 99999999999999999999]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"a List length max past the range": {
			body: "abstract type P {\n    x List<String>[1, 5]\n}\n" +
				"type C extends P {\n    id String primary\n    x List<String>[2, 99999999999999999999]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"an enum value written twice": {
			body: "abstract type P {\n    x Enum[\"a\", \"b\"]\n}\n" +
				"type C extends P {\n    id String primary\n    x Enum[\"a\", \"c\", \"c\"]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"an empty enum value": {
			body: "abstract type P {\n    x Enum[\"a\", \"b\"]\n}\n" +
				"type C extends P {\n    id String primary\n    x Enum[\"a\", \"c\", \"\"]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"an enum of one value, which is built and judged": {
			body: "abstract type P {\n    x Enum[\"a\", \"b\"]\n}\n" +
				"type C extends P {\n    id String primary\n    x Enum[\"c\"]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"inverted Integer bounds, on the supertype": {
			body: parentOwner + "    x Integer[5, 1]\n}\n" +
				"type C extends P {\n    x Integer[2, 3]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"inverted bounds, on the supertype": {
			body: parentOwner + "    n Float[5.5, 1.5]\n}\n" +
				"type C extends P {\n    n Float[0, 5]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"a refused bound against another kind": {
			body: "abstract type P {\n    n String\n}\n" +
				"type C extends P {\n    id String primary\n    n Integer[" + tooBig + ", 3]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"a refused bound against another kind, in two parents": {
			body: "abstract type M1 {\n    n Integer[" + tooBig + ", 3]\n}\nabstract type M2 {\n    n String\n}\n" +
				"type C extends M1, M2 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"a refused List element against an element of another kind": {
			body: "abstract type P {\n    l List<String>\n}\n" +
				"type C extends P {\n    id String primary\n    l List<Integer[" + tooBig + ", 3]>\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"a refused bound that widens a required property to an optional one": {
			body: "abstract type P {\n    n Integer[0, 5] required\n}\n" +
				"type C extends P {\n    id String primary\n    n Integer[" + tooBig + ", 3]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"an edge property that lost a bound, against another kind": {
			body: edgeTarget + parentOwner + "    --> LINK (one) B {\n        w String\n    }\n}\n" +
				"type C extends P {\n    --> LINK (one) B {\n        w Integer[0, " + tooBig + "]\n    }\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_RELATION_COLLISION: 1},
		},
		"two parents that conflict, beside a third that lost an argument": {
			body: "abstract type M1 {\n    s Pattern[\"a\"]\n}\nabstract type M2 {\n    s Pattern[\"b\"]\n}\nabstract type M3 {\n    s Pattern[\"(\"]\n}\n" +
				"type C extends M3, M1, M2 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"two Integer parents that conflict, beside a third that lost a bound": {
			body: "abstract type M1 {\n    n Integer[0, 5]\n}\nabstract type M2 {\n    n Integer[10, 20]\n}\nabstract type M3 {\n    n Integer[" + tooBig + ", _]\n}\n" +
				"type C extends M1, M2, M3 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"two parents that agree, beside a third that lost a bound": {
			body: "abstract type M1 {\n    n Integer[0, 5]\n}\nabstract type M2 {\n    n Integer[1, 3]\n}\nabstract type M3 {\n    n Integer[" + tooBig + ", _]\n}\n" +
				"type C extends M1, M2, M3 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"an own declaration that lost a bound keeps the annotation it drops": {
			body: "abstract type P {\n    x Integer[0, 3] @index\n}\n" +
				"type C extends P {\n    id String primary\n    x Integer[" + tooBig + ", 2]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.W_ANNOTATION_SHADOWED: 1},
		},
		"edge patterns from three parents, one that does not compile": {
			body: edgeTarget + "abstract type M1 {\n    --> LINK (one) B { w Pattern[\"a\"] }\n}\n" +
				"abstract type M2 {\n    --> LINK (one) B { w Pattern[\"b\"] }\n}\n" +
				"abstract type M3 {\n    --> LINK (one) B { w Pattern[\"(\"] }\n}\n" +
				"type C extends M3, M1, M2 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_RELATION_COLLISION: 1},
		},
		"edge properties of two kinds, the refused one last": {
			body: edgeTarget + edgeKinds + "type C extends M1, M2, M3 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_RELATION_COLLISION: 1},
		},
		"edge properties of two kinds, the other kind first": {
			body: edgeTarget + edgeKinds + "type C extends M2, M1, M3 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_RELATION_COLLISION: 1},
		},
		"edge properties of two kinds, the refused one first": {
			body: edgeTarget + edgeKinds + "type C extends M3, M2, M1 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_RELATION_COLLISION: 1},
		},
		"edge definitions that each lost an argument, two apart where none was lost": {
			body: edgeTarget +
				"abstract type M1 {\n    --> LINK (one) B { w Integer[" + tooBig + ", 3]  v Integer[0, 3] }\n}\n" +
				"abstract type M2 {\n    --> LINK (one) B { w Integer[0, 3]  v Integer[" + tooBig + ", 5] }\n}\n" +
				"abstract type M3 {\n    --> LINK (one) B { w Integer[0, 5]  v Integer[" + tooBig + ", 5] }\n}\n" +
				"type C extends M1, M2, M3 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 3, diag.E_RELATION_COLLISION: 1},
		},
		"two rivals apart, and a refused one that could equal either, extends M1, M5, M6, M7": {
			body: edgeTarget + edgeBridge + "type C extends M1, M5, M6, M7 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_RELATION_COLLISION: 2},
		},
		"two rivals apart, and a refused one that could equal either, extends M1, M6, M7, M5": {
			body: edgeTarget + edgeBridge + "type C extends M1, M6, M7, M5 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_RELATION_COLLISION: 2},
		},
		"two rivals apart, and a refused one that could equal either, extends M1, M7, M5, M6": {
			body: edgeTarget + edgeBridge + "type C extends M1, M7, M5, M6 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_RELATION_COLLISION: 2},
		},
		"three rivals that each lost an argument, the first and last apart, extends M1, N1, N2, N3": {
			body: edgeTarget + edgeBridge + edgeChain + "type C extends M1, N1, N2, N3 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 5, diag.E_RELATION_COLLISION: 2},
		},
		"three rivals that each lost an argument, the first and last apart, extends M1, N2, N1, N3": {
			body: edgeTarget + edgeBridge + edgeChain + "type C extends M1, N2, N1, N3 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 5, diag.E_RELATION_COLLISION: 2},
		},
		"three rivals that each lost an argument, the first and last apart, extends M1, N3, N2, N1": {
			body: edgeTarget + edgeBridge + edgeChain + "type C extends M1, N3, N2, N1 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 5, diag.E_RELATION_COLLISION: 2},
		},
		"four definitions that each lost an argument, extends Q, N1, N2, N3": {
			body: edgeTarget + edgeChain + edgeOtherKind + "type C extends Q, N1, N2, N3 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 5, diag.E_RELATION_COLLISION: 2},
		},
		"four definitions that each lost an argument, extends N2, Q, N1, N3": {
			body: edgeTarget + edgeChain + edgeOtherKind + "type C extends N2, Q, N1, N3 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 5, diag.E_RELATION_COLLISION: 2},
		},
		"four definitions that each lost an argument, extends N3, N1, Q, N2": {
			body: edgeTarget + edgeChain + edgeOtherKind + "type C extends N3, N1, Q, N2 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 5, diag.E_RELATION_COLLISION: 2},
		},
		"a refused bound in one parent's key, the other parent's property no key": {
			body: "abstract type M1 {\n    n String[1, 99999999999999999999] primary\n}\nabstract type M2 {\n    n String[1, 5]\n}\n" +
				"type C extends M1, M2 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"a required edge property and an optional one that lost a bound": {
			body: edgeTarget + "abstract type M1 {\n    --> LINK (one) B { w Integer[0, 5] required }\n}\n" +
				"abstract type M2 {\n    --> LINK (one) B { w Integer[" + tooBig + ", 5] }\n}\n" +
				"type C extends M1, M2 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_RELATION_COLLISION: 1},
		},
		"two own relations under one field, one with an edge bound refused": {
			body: edgeTarget + "type U {\n    id String primary\n}\ntype C {\n    id String primary\n" +
				"    --> WORKS_AT B { w Integer[0, " + tooBig + "] }\n    --> Works_At U\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_INVALID_NAME: 1},
		},
		"two own relations under one field, the refused one second": {
			body: edgeTarget + "type U {\n    id String primary\n}\ntype C {\n    id String primary\n" +
				"    --> Works_At U\n    --> WORKS_AT B { w Integer[0, " + tooBig + "] }\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_INVALID_NAME: 1},
		},
		"a pattern that does not compile, as a primary key": {
			body: "type C {\n    s Pattern[\"(\"] primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_INVALID_PRIMARY_KEY_TYPE: 1},
		},
		"a List whose element lost a bound, as an edge property": {
			body: edgeTarget + parentOwner + "    --> LINK (one) B {\n        w List<Integer[" + tooBig + ", 3]>\n    }\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_INVALID_EDGE_PROPERTY_TYPE: 1},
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

// A relation collision beside a definition whose edge argument the parser
// refused is judged against the first definition that refused nothing. Its
// report names that definition, which is the kept one only when it came first.
func TestLoad_ACollisionBesideARefusedEdgeNamesItsReference(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		extends string
		want    map[int]string
	}{
		"the reference kept": {
			extends: "M2, M3, M1",
			want: map[int]string{
				9: "surviving definition declared here", 12: "conflicting definition declared here",
				6: "conflicting definition declared here",
			},
		},
		"the reference not kept": {
			extends: "M3, M2, M1",
			want: map[int]string{
				9: "definition declared here", 12: "conflicting definition declared here",
				6: "conflicting definition declared here",
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body := "schema \"main\"\n" + edgeTarget + edgeKinds + "type C extends " + tt.extends + " {\n    id String primary\n}\n"
			res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte(body)})
			wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_RELATION_COLLISION: 1})
			got := map[int]string{}
			for issue := range res.Issues() {
				if issue.Code() == diag.E_RELATION_COLLISION {
					for _, r := range issue.Related() {
						got[r.Span.Start.Line] = r.Message
					}
				}
			}
			if !maps.Equal(got, tt.want) {
				t.Errorf("related by line = %v, want %v", got, tt.want)
			}
		})
	}
}

// A rival that lost an edge argument joins every group of rivals it could
// equal, so each collision names it, in any order of the extends clause.
func TestLoad_ARefusedRivalJoinsEachGroupItCouldEqual(t *testing.T) {
	t.Parallel()
	for _, extends := range []string{"M1, M5, M6, M7", "M1, M6, M7, M5", "M1, M7, M5, M6"} {
		t.Run(extends, func(t *testing.T) {
			t.Parallel()
			body := "schema \"main\"\n" + edgeTarget + edgeBridge + "type C extends " + extends + " {\n    id String primary\n}\n"
			res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte(body)})
			var got []string
			for issue := range res.Issues() {
				if issue.Code() != diag.E_RELATION_COLLISION {
					continue
				}
				var lines []int
				for _, r := range issue.Related() {
					lines = append(lines, r.Span.Start.Line)
				}
				slices.Sort(lines)
				got = append(got, fmt.Sprint(lines))
			}
			slices.Sort(got)
			if want := []string{"[6 9 12]", "[6 9 15]"}; !slices.Equal(got, want) {
				t.Errorf("related lines per collision = %q, want %q", got, want)
			}
		})
	}
}

// When every definition of a relation lost an edge argument and each could equal
// the first declared, the collision names the first declared pair that could
// not be equal, in any order of the extends clause.
func TestLoad_ACollisionAmongRefusedDefinitionsNamesTheFirstDeclaredPair(t *testing.T) {
	t.Parallel()
	const mixins = "abstract type F1 {\n    --> LINK (one) B { w String[99999999999999999999, 1]  v Integer[" + tooBig + ", 5]  z Integer[0, 1] }\n}\n" +
		"abstract type F2 {\n    --> LINK (one) B { w String[1, 2]  v Integer[0, 3]  z Integer[" + tooBig + ", 1] }\n}\n" +
		"abstract type F3 {\n    --> LINK (one) B { w String[3, 4]  v Integer[0, 3]  z Integer[" + tooBig + ", 1] }\n}\n"
	for _, extends := range []string{"F1, F2, F3", "F3, F2, F1", "F2, F3, F1"} {
		t.Run(extends, func(t *testing.T) {
			t.Parallel()
			body := "schema \"main\"\n" + edgeTarget + mixins + "type C extends " + extends + " {\n    id String primary\n}\n"
			res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte(body)})
			wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 4, diag.E_RELATION_COLLISION: 1})
			for issue := range res.Issues() {
				if issue.Code() == diag.E_RELATION_COLLISION && !strings.Contains(issue.Message(), "from F2 and F3") {
					t.Errorf("message = %q, want it to name F2 and F3", issue.Message())
				}
			}
		})
	}
}
