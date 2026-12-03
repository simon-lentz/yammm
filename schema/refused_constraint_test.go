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
	// M3 with its minimum refused and its maximum M1's, and M2 of another kind.
	edgeKinds = "abstract type M1 {\n    --> LINK (one) B { w Integer[0, 3] }\n}\n" +
		"abstract type M2 {\n    --> LINK (one) B { w String }\n}\n" +
		"abstract type M3 {\n    --> LINK (one) B { w Integer[" + tooBig + ", 3] }\n}\n"
	// edgeBridge declares one edge property four ways: M1 of one kind, M6 and
	// M7 of another and apart, and M5 of M6's kind with both bounds refused.
	edgeBridge = "abstract type M1 {\n    --> LINK (one) B { w Integer[0, 3] }\n}\n" +
		"abstract type M5 {\n    --> LINK (one) B { w String[99999999999999999999, 99999999999999999999] }\n}\n" +
		"abstract type M6 {\n    --> LINK (one) B { w String[1, 2] }\n}\n" +
		"abstract type M7 {\n    --> LINK (one) B { w String[3, 4] }\n}\n"
	// edgeChain declares three definitions that each lost an argument: N1 could
	// equal N2 and N2 could equal N3, but N1 and N3 differ in v, which neither
	// refused. None could equal M1 of edgeBridge.
	edgeChain = "abstract type N1 {\n    --> LINK (one) B { w String[99999999999999999999, 2]  v Integer[0, 3]  z Integer[0, 1] }\n}\n" +
		"abstract type N2 {\n    --> LINK (one) B { w String[99999999999999999999, 2]  v Integer[" + tooBig + ", " + tooBig + "]  z Integer[0, 1] }\n}\n" +
		"abstract type N3 {\n    --> LINK (one) B { w String[1, 2]  v Integer[0, 5]  z Integer[" + tooBig + ", 1] }\n}\n"
	// edgeOtherKind declares Q, whose w is an Integer with a bound refused, so it
	// could equal none of edgeChain's definitions.
	edgeOtherKind = "abstract type Q {\n    --> LINK (one) B { w Integer[" + tooBig + ", 1]  v Integer[0, 3]  z Integer[0, 1] }\n}\n"
)

// A constraint whose argument the parser refused keeps its kind. Against a
// definition of the same kind its inheritance verdict is withheld when the
// argument its author wrote could make the two agree, and judged by the
// arguments it kept otherwise; against any other definition, and under every
// rule that reads the kind, it is judged.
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
		"a List whose element lost a bound, apart from the other parent's element by the bound it kept": {
			body: "abstract type A {\n    xs List<Integer[" + tooBig + ", 5]>\n}\nabstract type B {\n    xs List<Integer[10, 20]>\n}\n" +
				"type C extends A, B {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"a List whose element lost a bound, sharing values with the other parent's element by the bound it kept": {
			body: "abstract type A {\n    xs List<Integer[" + tooBig + ", 15]>\n}\nabstract type B {\n    xs List<Integer[10, 20]>\n}\n" +
				"type C extends A, B {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"a kept max beyond the supertype's, on the subtype": {
			body: "abstract type P {\n    x Integer[0, 5]\n}\n" +
				"type C extends P {\n    id String primary\n    x Integer[" + tooBig + ", 10]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"a kept min below the supertype's, on the subtype": {
			body: "abstract type P {\n    x Float[1.0, 5.0]\n}\n" +
				"type C extends P {\n    id String primary\n    x Float[0.5, 1.0e999]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"a supertype's kept max below the subtype's": {
			body: parentOwner + "    x Integer[" + tooBig + ", 3]\n}\n" +
				"type C extends P {\n    x Integer[1, 10]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"a List whose kept length max lies beyond the supertype's": {
			body: "abstract type P {\n    x List<Integer>[1, 3]\n}\n" +
				"type C extends P {\n    id String primary\n    x List<Integer>[99999999999999999999, 10]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"a String whose kept length lies beyond the supertype's": {
			body: "abstract type P {\n    x String[1, 5]\n}\n" +
				"type C extends P {\n    id String primary\n    x String[99999999999999999999, 8]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"an edge property whose kept bound differs": {
			body: edgeTarget + parentOwner + "    --> LINK (one) B {\n        w Integer[0, 5]\n    }\n}\n" +
				"type C extends P {\n    --> LINK (one) B {\n        w Integer[" + tooBig + ", 3]\n    }\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_RELATION_COLLISION: 1},
		},
		"a Vector dimension out of range, against a Vector": {
			body: "abstract type P {\n    v Vector[3]\n}\n" +
				"type C extends P {\n    id String primary\n    v Vector[0]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"a Vector dimension past the maximum, in the first of two parents": {
			body: "abstract type M1 {\n    v Vector[65537]\n}\nabstract type M2 {\n    v Vector[3]\n}\n" +
				"type C extends M1, M2 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"a maximum left unbounded beside a refused minimum, against a bounded supertype": {
			body: "abstract type P {\n    x Integer[0, 5]\n}\n" +
				"type C extends P {\n    id String primary\n    x Integer[" + tooBig + ", _]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"a maximum at the domain's edge beside a refused minimum, against a bounded supertype": {
			body: "abstract type P {\n    x Integer[0, 5]\n}\n" +
				"type C extends P {\n    id String primary\n    x Integer[" + tooBig + ", 9223372036854775807]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"a Float maximum at the domain's edge beside a refused minimum": {
			body: "abstract type P {\n    x Float[0.0, 1.0]\n}\n" +
				"type C extends P {\n    id String primary\n    x Float[-1.0e999, 1.7976931348623157e308]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"a refused minimum beside a kept maximum inside the supertype's": {
			body: "abstract type P {\n    x Integer[0, 5]\n}\n" +
				"type C extends P {\n    id String primary\n    x Integer[" + tooBig + ", 3]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"a List length maximum left unbounded beside a refused minimum": {
			body: "abstract type P {\n    x List<Integer>[1, 3]\n}\n" +
				"type C extends P {\n    id String primary\n    x List<Integer>[99999999999999999999, _]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"a List element's maximum left unbounded beside a refused minimum": {
			body: "abstract type P {\n    x List<Integer[0, 5]>\n}\n" +
				"type C extends P {\n    id String primary\n    x List<Integer[" + tooBig + ", _]>\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"an edge property whose maximum is left unbounded beside a refused minimum": {
			body: edgeTarget + parentOwner + "    --> LINK (one) B {\n        w Integer[0, 3]\n    }\n}\n" +
				"type C extends P {\n    --> LINK (one) B {\n        w Integer[" + tooBig + ", _]\n    }\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_RELATION_COLLISION: 1},
		},
		"two supertypes' Enums, one with a value lost, apart by two kept values": {
			body: "abstract type M1 {\n    x Enum[\"a\", \"b\"]\n}\nabstract type M2 {\n    x Enum[\"c\", \"d\", \"\"]\n}\n" +
				"type C extends M1, M2 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"two supertypes' Enums, one with a value lost that could join them": {
			body: "abstract type M1 {\n    x Enum[\"a\", \"b\"]\n}\nabstract type M2 {\n    x Enum[\"a\", \"\"]\n}\n" +
				"type C extends M1, M2 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"an edge Enum with a value lost, apart by two kept values": {
			body: edgeTarget + parentOwner + "    --> LINK (one) B {\n        w Enum[\"a\", \"b\"]\n    }\n}\n" +
				"type C extends P {\n    --> LINK (one) B {\n        w Enum[\"c\", \"d\", \"\"]\n    }\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_RELATION_COLLISION: 1},
		},
		"a List of Vectors with a length refused, against a List of another dimension": {
			body: "abstract type P {\n    x List<Vector[4]>\n}\n" +
				"type C extends P {\n    id String primary\n    x List<Vector[3]>[99999999999999999999, 5]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"two supertypes' Lists of Vectors of two dimensions, one with a length refused": {
			body: "abstract type M1 {\n    x List<Vector[4]>\n}\nabstract type M2 {\n    x List<Vector[3]>[99999999999999999999, 5]\n}\n" +
				"type C extends M2, M1 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"a List of unknown element whose lengths the subtype's refused minimum could meet": {
			body: "abstract type P {\n    x List<Nope>[2, 5]\n}\n" +
				"type C extends P {\n    id String primary\n    x List<String>[99999999999999999999, 5]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_UNKNOWN_TYPE: 1},
		},
		"a minimum left unbounded beside a refused maximum, against a bounded supertype": {
			body: "abstract type P {\n    x Integer[0, 5]\n}\n" +
				"type C extends P {\n    id String primary\n    x Integer[_, " + tooBig + "]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"an edge property whose minimum is left unbounded beside a refused maximum": {
			body: edgeTarget + parentOwner + "    --> LINK (one) B {\n        w Integer[0, 5]\n    }\n}\n" +
				"type C extends P {\n    --> LINK (one) B {\n        w Integer[_, " + tooBig + "]\n    }\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_RELATION_COLLISION: 1},
		},
		"an inverted edge range decides nothing beside a refused bound": {
			body: edgeTarget + parentOwner + "    --> LINK (one) B {\n        w Integer[5, 1]\n    }\n}\n" +
				"type C extends P {\n    --> LINK (one) B {\n        w Integer[" + tooBig + ", 2]\n    }\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 2},
		},
		"an edge Enum with a value lost, inside a wider one by more values than it lost": {
			body: edgeTarget + parentOwner + "    --> LINK (one) B {\n        w Enum[\"a\", \"b\", \"\"]\n    }\n}\n" +
				"type C extends P {\n    --> LINK (one) B {\n        w Enum[\"a\", \"b\", \"c\", \"d\"]\n    }\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_RELATION_COLLISION: 1},
		},
		"two edge Enums that each lost a value, the later wider by more values than the first lost": {
			body: edgeTarget + parentOwner + "    --> LINK (one) B {\n        w Enum[\"a\", \"b\", \"\"]\n    }\n}\n" +
				"type C extends P {\n    --> LINK (one) B {\n        w Enum[\"a\", \"b\", \"c\", \"d\", \"\"]\n    }\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 2, diag.E_RELATION_COLLISION: 1},
		},
		"an edge Enum wider by more values than the other lost, the wider one inherited": {
			body: edgeTarget + parentOwner + "    --> LINK (one) B {\n        w Enum[\"a\", \"b\", \"c\", \"d\"]\n    }\n}\n" +
				"type C extends P {\n    --> LINK (one) B {\n        w Enum[\"a\", \"b\", \"\"]\n    }\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_RELATION_COLLISION: 1},
		},
		"a Vector dimension that does not parse, against a Vector": {
			body: "abstract type P {\n    v Vector[3]\n}\n" +
				"type C extends P {\n    id String primary\n    v Vector[99999999999999999999]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"an inverted kept range decides nothing beside a refused bound": {
			body: "abstract type P {\n    x List<Integer[0, 3]>\n}\n" +
				"type C extends P {\n    id String primary\n    x List<Integer[-5, -10]>[99999999999999999999, 3]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 2},
		},
		"an edge property whose kept minimum differs": {
			body: edgeTarget + parentOwner + "    --> LINK (one) B {\n        w Integer[0, 5]\n    }\n}\n" +
				"type C extends P {\n    --> LINK (one) B {\n        w Integer[2, " + tooBig + "]\n    }\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_RELATION_COLLISION: 1},
		},
		"a Vector dimension out of range, against another kind": {
			body: "abstract type P {\n    x Integer\n}\n" +
				"type C extends P {\n    id String primary\n    x Vector[0]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"a List of a Vector whose dimension is out of range, against another kind": {
			body: "abstract type P {\n    x Integer\n}\n" +
				"type C extends P {\n    id String primary\n    x List<Vector[0]>\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"a List of a Vector whose dimension is out of range, against a List of another element": {
			body: "abstract type M1 {\n    x List<Integer>[10, _]\n}\nabstract type M2 {\n    x List<Vector[0]>[1, 5]\n}\n" +
				"type C extends M1, M2 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"a Vector dimension out of range, as a primary key": {
			body: "type C {\n    v Vector[0] primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_INVALID_PRIMARY_KEY_TYPE: 1},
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
		"an enum value written twice, beside a kept value the supertype does not hold": {
			body: "abstract type P {\n    x Enum[\"a\", \"b\"]\n}\n" +
				"type C extends P {\n    id String primary\n    x Enum[\"a\", \"c\", \"c\"]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"an empty enum value, beside a kept value the supertype does not hold": {
			body: "abstract type P {\n    x Enum[\"a\", \"b\"]\n}\n" +
				"type C extends P {\n    id String primary\n    x Enum[\"a\", \"c\", \"\"]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
		},
		"an empty enum value in the supertype, which could hold the subtype's one value outside it": {
			body: "abstract type P {\n    x Enum[\"a\", \"b\", \"\"]\n}\n" +
				"type C extends P {\n    id String primary\n    x Enum[\"a\", \"c\"]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1},
		},
		"an empty enum value in the supertype, which cannot hold the subtype's two values outside it": {
			body: "abstract type P {\n    x Enum[\"a\", \"b\", \"\"]\n}\n" +
				"type C extends P {\n    id String primary\n    x Enum[\"c\", \"d\"]\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_PROPERTY_CONFLICT: 1},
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
				"abstract type M1 {\n    --> LINK (one) B { w Integer[" + tooBig + ", " + tooBig + "]  v Integer[0, 3] }\n}\n" +
				"abstract type M2 {\n    --> LINK (one) B { w Integer[0, 3]  v Integer[" + tooBig + ", 3] }\n}\n" +
				"abstract type M3 {\n    --> LINK (one) B { w Integer[0, 5]  v Integer[" + tooBig + ", 3] }\n}\n" +
				"type C extends M1, M2, M3 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 4, diag.E_RELATION_COLLISION: 1},
		},
		"two rivals apart, and a refused one that could equal either, extends M1, M5, M6, M7": {
			body: edgeTarget + edgeBridge + "type C extends M1, M5, M6, M7 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 2, diag.E_RELATION_COLLISION: 2},
		},
		"two rivals apart, and a refused one that could equal either, extends M1, M6, M7, M5": {
			body: edgeTarget + edgeBridge + "type C extends M1, M6, M7, M5 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 2, diag.E_RELATION_COLLISION: 2},
		},
		"two rivals apart, and a refused one that could equal either, extends M1, M7, M5, M6": {
			body: edgeTarget + edgeBridge + "type C extends M1, M7, M5, M6 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 2, diag.E_RELATION_COLLISION: 2},
		},
		"three rivals that each lost an argument, the first and last apart, extends M1, N1, N2, N3": {
			body: edgeTarget + edgeBridge + edgeChain + "type C extends M1, N1, N2, N3 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 7, diag.E_RELATION_COLLISION: 2},
		},
		"three rivals that each lost an argument, the first and last apart, extends M1, N2, N1, N3": {
			body: edgeTarget + edgeBridge + edgeChain + "type C extends M1, N2, N1, N3 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 7, diag.E_RELATION_COLLISION: 2},
		},
		"three rivals that each lost an argument, the first and last apart, extends M1, N3, N2, N1": {
			body: edgeTarget + edgeBridge + edgeChain + "type C extends M1, N3, N2, N1 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 7, diag.E_RELATION_COLLISION: 2},
		},
		"four definitions that each lost an argument, extends Q, N1, N2, N3": {
			body: edgeTarget + edgeChain + edgeOtherKind + "type C extends Q, N1, N2, N3 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 6, diag.E_RELATION_COLLISION: 2},
		},
		"four definitions that each lost an argument, extends N2, Q, N1, N3": {
			body: edgeTarget + edgeChain + edgeOtherKind + "type C extends N2, Q, N1, N3 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 6, diag.E_RELATION_COLLISION: 2},
		},
		"four definitions that each lost an argument, extends N3, N1, Q, N2": {
			body: edgeTarget + edgeChain + edgeOtherKind + "type C extends N3, N1, Q, N2 {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 6, diag.E_RELATION_COLLISION: 2},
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
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_INVALID_NAME: 1, diag.E_DUPLICATE_RELATION: 1},
		},
		"two own relations under one field, the refused one second": {
			body: edgeTarget + "type U {\n    id String primary\n}\ntype C {\n    id String primary\n" +
				"    --> Works_At U\n    --> WORKS_AT B { w Integer[0, " + tooBig + "] }\n}\n",
			want: map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 1, diag.E_INVALID_NAME: 1, diag.E_DUPLICATE_RELATION: 1},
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
	const mixins = "abstract type F1 {\n    --> LINK (one) B { w String[99999999999999999999, 99999999999999999999]  v Integer[" + tooBig + ", 3]  z Integer[0, 1] }\n}\n" +
		"abstract type F2 {\n    --> LINK (one) B { w String[1, 2]  v Integer[0, 3]  z Integer[" + tooBig + ", 1] }\n}\n" +
		"abstract type F3 {\n    --> LINK (one) B { w String[3, 4]  v Integer[0, 3]  z Integer[" + tooBig + ", 1] }\n}\n"
	for _, extends := range []string{"F1, F2, F3", "F3, F2, F1", "F2, F3, F1"} {
		t.Run(extends, func(t *testing.T) {
			t.Parallel()
			body := "schema \"main\"\n" + edgeTarget + mixins + "type C extends " + extends + " {\n    id String primary\n}\n"
			res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte(body)})
			wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_CONSTRAINT: 5, diag.E_RELATION_COLLISION: 1})
			for issue := range res.Issues() {
				if issue.Code() == diag.E_RELATION_COLLISION && !strings.Contains(issue.Message(), "from F2 and F3") {
					t.Errorf("message = %q, want it to name F2 and F3", issue.Message())
				}
			}
		})
	}
}
