package schema_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
)

// A declaration that is a syntax error after its name still declares the name,
// and a body that lost a member may hold the member an invariant reads: the
// E_SYNTAX is the one report, and no reference repeats it.
func TestLoad_ALostDeclarationIsReportedOnce(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		body string
		want map[diag.Code]int
	}{
		"a datatype lost after its name, named by two properties": {
			body: "type Age = Integer[0 5]\ntype T {\n    id String primary\n    a Age\n    b List<Age>\n}\n",
			want: map[diag.Code]int{diag.E_SYNTAX: 1},
		},
		"a type lost after its name, the target of three relations": {
			body: "type T extends {\n    id String primary\n}\ntype A {\n    id String primary\n    --> R1 (one) T\n    --> R2 (one) T\n    --> R3 (one) T\n}\n",
			want: map[diag.Code]int{diag.E_SYNTAX: 1},
		},
		"a type lost after its modifiers and name, extended": {
			body: "abstract part type B {\n    x String\n}\ntype S extends B {\n    id String primary\n}\n",
			want: map[diag.Code]int{diag.E_SYNTAX: 1},
		},
		"a type with two modifiers, after a lost datatype": {
			body: "type A = Integer[0 5]\nabstract part type B {\n    x String\n}\ntype S extends B {\n    id String primary\n    a A\n}\n",
			want: map[diag.Code]int{diag.E_SYNTAX: 2},
		},
		"an edge body lost, read by an invariant": {
			body: "type B {\n    id String primary\n}\ntype A {\n    id String primary\n    --> OWNER (one) B { since }\n    ! \"owned\" OWNER != nil\n}\n",
			want: map[diag.Code]int{diag.E_SYNTAX: 1},
		},
		"a lost member, read through a supertype": {
			body: "abstract type P {\n    n Integer[0 5]\n}\ntype C extends P {\n    id String primary\n    ! \"pos\" n > 0\n}\n",
			want: map[diag.Code]int{diag.E_SYNTAX: 1},
		},
		"a lost member read as a variable": {
			body: "type T {\n    id String primary\n    y Integer[1 2]\n    ! \"pos\" $y > 0\n}\n",
			want: map[diag.Code]int{diag.E_SYNTAX: 1},
		},
		"a member read through a composition to a type that lost one": {
			body: "part type Aa {\n    n String\n    y Integer[1 2]\n}\ntype T {\n    id String primary\n    *-> PA (one) Aa\n    ! \"u\" PA.name == \"z\"\n}\n",
			want: map[diag.Code]int{diag.E_SYNTAX: 1},
		},
		"a member one alternative lacks, after one that lost a member": {
			body: partsReadByChoice("Aa", "Bb"),
			want: map[diag.Code]int{diag.E_SYNTAX: 1, diag.E_UNKNOWN_PROPERTY: 1},
		},
		"a member one alternative lacks, before one that lost a member": {
			body: partsReadByChoice("Zz", "Bb"),
			want: map[diag.Code]int{diag.E_SYNTAX: 1, diag.E_UNKNOWN_PROPERTY: 1},
		},
		"a type and its lost duplicate, named as a datatype": {
			body: "type Money {\n    id String primary\n}\ntype Money extends {\ntype A {\n    id String primary\n    m Money\n}\n",
			want: map[diag.Code]int{diag.E_SYNTAX: 1, diag.E_DUPLICATE_TYPE: 1, diag.E_UNKNOWN_TYPE: 1},
		},
		"a datatype and its lost duplicate, named as a relation target": {
			body: "type Money = Integer\ntype Money = Integer[0 5]\ntype A {\n    id String primary\n    --> R (one) Money\n}\n",
			want: map[diag.Code]int{diag.E_SYNTAX: 1, diag.E_DUPLICATE_TYPE: 1, diag.E_UNKNOWN_TYPE: 1},
		},
		"a member one alternative lacks, beside ones that lost a member or a supertype": {
			body: "part type A extends Nope {\n    k String primary\n}\npart type L {\n    k String primary\n    y Integer[1 2]\n}\n" +
				"part type B {\n    k String primary\n}\ntype H {\n    id String primary\n" +
				"    *-> A_SLOT (one) A\n    *-> L_SLOT (one) L\n    *-> B_SLOT (one) B\n" +
				"    ! \"v\" ((L_SLOT -> Default(B_SLOT)) -> Default(A_SLOT)).x > 0\n}\n",
			want: map[diag.Code]int{diag.E_SYNTAX: 1, diag.E_UNKNOWN_TYPE: 1, diag.E_UNKNOWN_PROPERTY: 1},
		},
		"a member read beside a type that lost one is of unknown kind": {
			body: "part type L {\n    k String primary\n    y Integer[1 2]\n}\npart type B {\n    k String primary\n    x Integer\n}\n" +
				"type H {\n    id String primary\n    *-> L_SLOT (one) L\n    *-> B_SLOT (one) B\n" +
				"    ! \"v\" ((L_SLOT -> Default(B_SLOT)).x -> Upper) == \"A\"\n}\n",
			want: map[diag.Code]int{diag.E_SYNTAX: 1},
		},
		"a member one alternative lacks, which has a supertype that did not resolve": {
			body: "part type A extends Nope {\n    k String primary\n}\npart type B {\n    k String primary\n    x Integer\n}\n" +
				"type H {\n    id String primary\n    *-> A_SLOT (one) A\n    *-> B_SLOT (one) B\n" +
				"    ! \"v\" (A_SLOT -> Default(B_SLOT)).x > 0\n}\n",
			want: map[diag.Code]int{diag.E_UNKNOWN_TYPE: 1},
		},
		"an unknown name beside a lost declaration": {
			body: "type Age = Integer[0 5]\ntype T {\n    id String primary\n    a Nope\n}\n",
			want: map[diag.Code]int{diag.E_SYNTAX: 1, diag.E_UNKNOWN_TYPE: 1},
		},
		"an unknown member read on a type that lost none": {
			body: "type Age = Integer[0 5]\ntype T {\n    id String primary\n    ! \"pos\" n > 0\n}\n",
			want: map[diag.Code]int{diag.E_SYNTAX: 1, diag.E_UNKNOWN_PROPERTY: 1},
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

// A declaration that did not parse declares its name, so another declaration
// of the name is E_DUPLICATE_TYPE at the later one, whichever of the two did
// not parse, and names the first.
func TestLoad_ALostDeclarationTakesItsName(t *testing.T) {
	t.Parallel()
	const parsedType = "type B {\n    k String primary\n}\n"
	tests := map[string]struct {
		body string
		want []string
	}{
		"a lost datatype, then a type": {
			body: "type B = Integer[0 5]\n" + parsedType,
			want: []string{"E_SYNTAX@2:20", "E_DUPLICATE_TYPE@3:1 first 2:1"},
		},
		"a type, then a lost datatype": {
			body: parsedType + "type B = Integer[0 5]\n",
			want: []string{"E_DUPLICATE_TYPE@5:1 first 2:1", "E_SYNTAX@5:20"},
		},
		"a lost type, then a type": {
			body: "type B extends {\n}\n" + parsedType,
			want: []string{"E_SYNTAX@2:8", "E_DUPLICATE_TYPE@4:1 first 2:1"},
		},
		"a datatype that lost a bound, then a lost datatype": {
			body: "type B = Integer[" + tooBig + ", 5]\ntype B = Integer[0 5]\n",
			want: []string{"E_INVALID_CONSTRAINT@2:18", "E_DUPLICATE_TYPE@3:1 first 2:1", "E_SYNTAX@3:20"},
		},
		"two lost types": {
			body: "type B extends {\n}\ntype B extends {\n}\n",
			want: []string{"E_SYNTAX@2:8", "E_DUPLICATE_TYPE@4:1 first 2:1", "E_SYNTAX@4:8"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte("schema \"main\"\n" + tt.body)})
			var got []string
			for issue := range res.Issues() {
				at := issue.Span().Start
				var line strings.Builder
				fmt.Fprintf(&line, "%s@%d:%d", issue.Code(), at.Line, at.Column)
				for _, r := range issue.Related() {
					fmt.Fprintf(&line, " first %d:%d", r.Span.Start.Line, r.Span.Start.Column)
				}
				got = append(got, line.String())
			}
			slices.Sort(got)
			want := slices.Sorted(slices.Values(tt.want))
			if !slices.Equal(got, want) {
				t.Errorf("issues = %q, want %q", got, want)
			}
		})
	}
}

// partsReadByChoice declares a part type lost, which loses a member, and a part
// type kept, which lacks name, and reads name from whichever a choice selects.
// The names decide which of the two the checker visits first.
func partsReadByChoice(lost, kept string) string {
	return "part type " + lost + " {\n    n String\n    y Integer[1 2]\n}\npart type " + kept + " {\n    n String\n}\n" +
		"type T {\n    id String primary\n    flag Boolean\n    *-> PA (one) " + lost + "\n    *-> PB (one) " + kept + "\n" +
		"    ! \"u\" (flag ? { PA : PB }).name == \"z\"\n}\n"
}
