package schema_test

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/schema"
)

// relatedLines counts the related locations, by line, of the issues whose message names typeName.
func relatedLines(res diag.Result, typeName string) map[int]int {
	lines := make(map[int]int)
	for i := range res.Issues() {
		if strings.Contains(i.Message(), fmt.Sprintf("type %q", typeName)) {
			for _, r := range i.Related() {
				lines[r.Span.Start.Line]++
			}
		}
	}
	return lines
}

// Supertypes stand ancestor first. Members stand with the type's own first, then in that order, save that an
// inherited invariant comes from the nearest supertype first.
func TestLoad_InheritedMembersFollowTheLinearization(t *testing.T) {
	t.Parallel()
	s := loadOK(t, `schema "s"
type D extends C {
	d String
	n Integer[0, 9] required
	! "d" d != ""
}
abstract type C extends B {
	c String
	! "c" c != ""
}
abstract type B extends A {
	b String
	! "b" b != ""
}
abstract type A {
	a String primary
	n Integer
	! "a" a != ""
}
abstract type Left extends A {
	l String
	! "l" l != ""
}
abstract type Right extends A {
	r String
	! "r" r != ""
}
type Diamond extends Left, Right {
}
`)
	d := schemaType(t, s, "D")
	assert.Equal(t, []string{"A", "B", "C"}, memberNames(d.SuperTypes()))
	assert.Equal(t, []string{"d", "n", "a", "b", "c"}, memberNames(d.AllProperties()))
	assert.Equal(t, []string{"d", "c", "b", "a"}, memberNames(d.AllInvariants()))
	n := typeProperty(t, d, "n")
	assert.Equal(t, "Integer[0, 9]", n.Constraint().String())
	assert.True(t, n.IsRequired())

	diamond := schemaType(t, s, "Diamond")
	assert.Equal(t, []string{"A", "Left", "Right"}, memberNames(diamond.SuperTypes()))
	assert.Equal(t, []string{"a", "n", "l", "r"}, memberNames(diamond.AllProperties()))
	assert.Empty(t, memberNames(diamond.Invariants()))
	assert.Equal(t, []string{"l", "a", "r"}, memberNames(diamond.AllInvariants()))
}

// The linearization puts A before B, so a merge that walked it would give C the definitions B replaced.
func TestLoad_ASubtypeInheritsWhatItsSupertypeReplaced(t *testing.T) {
	t.Parallel()
	s := loadOK(t, `schema "s"
abstract type A {
	id String primary
	n Integer
	code String
	! "bound" n > 0
}
type B extends A {
	code String[1, 3]
	! "bound" n > 100
}
type C extends B {
}
`)
	c := schemaType(t, s, "C")
	var got []string
	for inv := range c.AllInvariants() {
		got = append(got, inv.Name()+": "+inv.Expression())
	}
	assert.Equal(t, []string{"bound: n > 100"}, got)
	assert.Equal(t, "String[1, 3]", typeProperty(t, c, "code").Constraint().String())
}

func TestInvariant_TwoAgreeingDefinitionsAreOne(t *testing.T) {
	t.Parallel()
	s := loadOK(t, `schema "s"
abstract type A1 {
	x Integer
	! "rule" x > 0
}
abstract type A2 {
	x Integer
	! "rule" x > 0
}
type T extends A1, A2 {
	id String primary
}
`)
	assert.Equal(t, []string{"rule"}, memberNames(schemaType(t, s, "T").AllInvariants()))
}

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
type D extends C, E { id String primary }`, []string{"C", "E"}},
		{"a definition equal to the rival", `
abstract type R {
	x Integer
	! "m" x == 2
}
abstract type G extends P, Q { y Integer }
type H extends G, R { id String primary }`, []string{"G"}},
		{"a pair met again below a type that only carries it", `
abstract type C extends P, Q { y Integer }
abstract type X extends C { z Integer }
abstract type Q2 extends Q { w Integer }
type Y extends X, Q2 { id String primary }`, []string{"C"}},
		{"a new rival below a judged pair", `
abstract type S {
	x Integer
	! "m" x == 3
}
abstract type C extends P, Q { y Integer }
type D extends C, S { id String primary }`, []string{"C", "D"}},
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
type V extends T, Z9 { id String primary }`, []string{"S1", "T", "U"}},
		{"a judged pair carried through a later supertype", `
abstract type C extends P, Q { y Integer }
abstract type Z { z Integer }
abstract type X extends Z, C { v Integer }
abstract type Q2 extends Q { w Integer }
type Y extends X, Q2 { id String primary }`, []string{"C"}},
		{"a re-declaration below a judged pair", `
abstract type C extends P, Q { y Integer }
abstract type T extends C {
	! "m" x == 2
}
abstract type P2 extends P { w Integer }
type U extends T, P2 { id String primary }`, []string{"C", "U"}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			res := loadStringErr(t, head+row.body)
			var got []string
			for i := range res.Issues() {
				assert.Equal(t, diag.E_INVARIANT_CONFLICT, i.Code(), i.Message())
				name, _, _ := strings.Cut(strings.TrimPrefix(i.Message(), "type \""), "\" inherits")
				got = append(got, name)
			}
			assert.Equal(t, row.where, got)
		})
	}
}

// A supertype's view keeps one definition of a pair it judged, so a pair of the others can first meet below.
func TestInvariant_TheConflictCountIgnoresTheExtendsOrder(t *testing.T) {
	t.Parallel()
	const defs = `schema "s"
abstract type X { ! "m" 1 > 2 }
abstract type Y { ! "m" 1 > 3 }
abstract type Z { ! "m" 1 > 4 }
`
	for _, a := range []string{"X, Y", "Y, X"} {
		for _, b := range []string{"X, Z", "Z, X"} {
			for _, c := range []string{"A, B", "B, A"} {
				src := defs + fmt.Sprintf("abstract type A extends %s { }\nabstract type B extends %s { }\nabstract type C extends %s { }\n", a, b, c)
				res := loadStringErr(t, src)
				wantCounts(t, res, map[diag.Code]int{diag.E_INVARIANT_CONFLICT: 3})
				assert.Equal(t, map[int]int{2: 1, 3: 1, 4: 1}, relatedLines(res, "C"), "A extends %s, B extends %s, C extends %s", a, b, c)
			}
		}
	}
}

func TestInvariant_AReplacedDefinitionMeetsNothingBelow(t *testing.T) {
	t.Parallel()
	loadOK(t, `schema "s"
abstract type X { ! "m" 1 > 2 }
abstract type E { ! "m" 1 > 3 }
abstract type A extends X { ! "m" 1 > 3 }
abstract type C extends A, E { }
`)
}

func TestInvariant_AReplacedConflictMeetsNothingBelow(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "s"
abstract type X { ! "m" 1 > 2 }
abstract type Y { ! "m" 1 > 3 }
abstract type Z { ! "m" 1 > 4 }
abstract type S extends X, Y { }
abstract type T extends S, Z { ! "m" 1 > 5 }
`)
	wantCounts(t, res, map[diag.Code]int{diag.E_INVARIANT_CONFLICT: 1})
}

func TestInvariant_ADefinitionEqualToTheKeptOneIsNoRival(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "s"
abstract type X1 { ! "m" 1 > 2 }
abstract type X2 { ! "m" 1 > 2 }
abstract type Y { ! "m" 1 > 3 }
abstract type Z { ! "m" 1 > 4 }
abstract type S extends X2, Y { }
abstract type A extends X1, S { }
abstract type T extends A, Z { }
`)
	wantCounts(t, res, map[diag.Code]int{diag.E_INVARIANT_CONFLICT: 2})
	assert.Equal(t, map[int]int{2: 1, 4: 1, 5: 1}, relatedLines(res, "T"))
}

func TestInvariant_ARivalOfARefusedLiteralIsNamed(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "s"
abstract type K { ! "m" 1 > 99999999999999999999 }
abstract type A { ! "m" 1 > 1 }
abstract type B { ! "m" 1 > 2 }
abstract type T extends K, A, B { }
`)
	assert.Equal(t, map[int]int{2: 1, 4: 1}, relatedLines(res, "T"))
}

func TestInvariant_ARivalReachedTwiceIsNamedOnce(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"
abstract type P {
	x Integer
	! "m" x == 1
}
abstract type Q {
	x Integer
	! "m" x == 2
}
abstract type M1 extends Q { y Integer }
abstract type M2 extends Q { z Integer }
type T extends P, M1, M2 { id String primary }`)
	wantCounts(t, res, map[diag.Code]int{diag.E_INVARIANT_CONFLICT: 1})
	var got []string
	for i := range res.Issues() {
		for _, r := range i.Related() {
			got = append(got, fmt.Sprintf("%d: %s", r.Span.Start.Line, r.Message))
		}
	}
	assert.Equal(t, []string{"4: kept definition declared here", "8: conflicting definition declared here"}, got)
}

func TestInvariant_ThreeRivalsAreOneConflict(t *testing.T) {
	t.Parallel()
	res := issuesOf(t, `abstract type A1 {
	x Integer
	! "rule" x > 0
}
abstract type A2 {
	x Integer
	! "rule" x < 100
}
abstract type A3 {
	x Integer
	! "rule" x != 50
}
type T extends A1, A2, A3 {
	id String primary
}
`)
	assert.Equal(t, []string{
		`E_INVARIANT_CONFLICT@14:1 type "T" inherits definitions of invariant "rule" with different expressions, "x > 0" and "x < 100"; expressions are compared structurally; kept definition declared here@4:2; conflicting definition declared here@8:2; conflicting definition declared here@12:2`,
	}, issueLines(res))
}

// Two definitions are one when their expressions encode alike, which a space after a minus does not change.
func TestInvariant_TheLiteralsDecideWhetherTwoDefinitionsConflict(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		one, other string
		conflicts  int
	}{
		{"f / 0.0 > 0.0", "f / -0.0 > 0.0", 1},
		{"n > -1", "n > -(1)", 1},
		{"n > -1", "n > - 1", 0},
		{"f > 1", "f > 1.0", 1},
		{"n > 0", "n > 0", 0},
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

func TestInherit_WhatACycleHoldsIgnoresTheDeclarationOrder(t *testing.T) {
	t.Parallel()
	const below = "abstract type T extends A, E { }\n"
	for name, member := range map[string][2]string{
		"property":  {"x Integer", "x String"},
		"invariant": {`! "m" 1 > 2`, `! "m" 1 > 3`},
		"relation":  {"--> R (one) T1", "--> R (one) T2"},
	} {
		types := fmt.Sprintf(`type T1 { id String primary }
type T2 { id String primary }
abstract type D { %s }
abstract type E { %s }
abstract type A extends B, D { }
abstract type B extends A, E { }
`, member[0], member[1])
		first, last := codeCounts(loadStringErr(t, "schema \"s\"\n"+below+types)), codeCounts(loadStringErr(t, "schema \"s\"\n"+types+below))
		assert.Equal(t, first, last, "%s: T declared first, then last", name)
	}
}

// On the second chain each type forms a new conflict on one invariant name.
func TestLoad_InvariantMergeCostIsLinearInTheChain(t *testing.T) {
	raceskip.Skip(t)
	inherited := func(n int) string {
		var b strings.Builder
		b.WriteString("schema \"s\"\n")
		for i := range n {
			ext := ""
			if i > 0 {
				ext = fmt.Sprintf(" extends T%d", i-1)
			}
			fmt.Fprintf(&b, "abstract type T%d%s {\n\tp%d Integer\n", i, ext, i)
			for j := range 8 {
				fmt.Fprintf(&b, "\t! \"m%d_%d\" p%d > %d\n", i, j, i, j)
			}
			b.WriteString("}\n")
		}
		return b.String()
	}
	conflicts := func(n int) string {
		var b strings.Builder
		b.WriteString("schema \"s\"\n")
		for i := range n {
			fmt.Fprintf(&b, "abstract type A%d {\n\tn Integer\n\t! \"m\" n > %d\n}\n", i, i)
		}
		b.WriteString("abstract type D0 extends A0 { }\n")
		for i := 1; i < n; i++ {
			fmt.Fprintf(&b, "abstract type D%d extends D%d, A%d { }\n", i, i-1, i)
		}
		return b.String()
	}
	allocs := func(src string) float64 {
		return testing.AllocsPerRun(3, func() { _, _ = schema.LoadString(t.Context(), src, "s.yammm") })
	}
	for name, source := range map[string]func(int) string{"inherited invariants": inherited, "a conflict per type": conflicts} {
		small, large := allocs(source(40)), allocs(source(80))
		assert.LessOrEqual(t, large, 2.2*small, "%s: allocations at 80 types, against %.0f at 40", name, small)
	}
}

// The issue stands at the group's first-declared type and names the shortest cycle through it.
func TestLoad_AnInheritanceCycleIsOneIssuePerGroup(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		body    string
		issues  int
		message string
		related []int
	}{
		"two types that each extend the first": {
			body: "type A extends B, C {\n    id String primary\n}\n" +
				"type B extends A {\n    k String primary\n}\n" +
				"type C extends A {\n    j String primary\n}\n",
			issues:  1,
			message: "inheritance cycle detected: A -> B -> A",
			related: []int{2, 2, 5, 8},
		},
		"a type that extends itself": {
			body:    "type A extends A {\n    id String primary\n}\n",
			issues:  1,
			message: "inheritance cycle detected: A -> A",
			related: []int{2},
		},
		"the shortest cycle through the first-declared type": {
			body: "type A extends B {\n    id String primary\n}\n" +
				"type B extends C, A {\n    k String primary\n}\n" +
				"type C extends A {\n    j String primary\n}\n",
			issues:  1,
			message: "inheritance cycle detected: A -> B -> A",
			related: []int{2, 5, 5, 8},
		},
		"two groups": {
			body: "type A extends B {\n    id String primary\n}\n" +
				"type B extends A {\n    k String primary\n}\n" +
				"type C extends C {\n    j String primary\n}\n",
			issues:  2,
			message: "inheritance cycle detected: A -> B -> A",
			related: []int{2, 5},
		},
		"a member that extends a type outside its group": {
			body: "type A extends B, O {\n    id String primary\n}\n" +
				"type B extends A {\n    k String primary\n}\n" +
				"abstract type O {\n    o String\n}\n",
			issues:  1,
			message: "inheritance cycle detected: A -> B -> A",
			related: []int{2, 5},
		},
		"a group that reaches a self-cycle": {
			body: "type A extends A {\n    id String primary\n}\n" +
				"type R extends D {\n    k String primary\n}\n" +
				"type D extends A, R {\n    j String primary\n}\n",
			issues:  2,
			message: "inheritance cycle detected: A -> A",
			related: []int{2},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte("schema \"main\"\n" + tt.body)})
			wantCounts(t, res, map[diag.Code]int{diag.E_INHERIT_CYCLE: tt.issues})
			first, ok := firstIssue(res, diag.E_INHERIT_CYCLE)
			require.True(t, ok)
			assert.Equal(t, tt.message, first.Message())
			assert.Equal(t, 2, first.Span().Start.Line, "the issue stands at the first-declared type")
			var lines []int
			for _, r := range first.Related() {
				lines = append(lines, r.Span.Start.Line)
			}
			slices.Sort(lines)
			assert.Equal(t, tt.related, lines)
		})
	}
}

// An imported supertype of the same name is another type. A member that declares no key draws nothing more,
// since its partner in the cycle may hold one.
func TestLoad_AnInheritanceCycleReadsLocalExtendsAlone(t *testing.T) {
	t.Parallel()
	const lib = "schema \"lib\"\nabstract type B {\n    x String\n}\nabstract type X {\n    x String\n}\n"
	sources := func(body string) map[string][]byte {
		return map[string][]byte{
			"main.yammm": []byte("schema \"main\"\nimport \"./lib\" as lib\n" + body),
			"lib.yammm":  []byte(lib),
		}
	}
	t.Run("a member that also extends an imported type", func(t *testing.T) {
		t.Parallel()
		res := loadSourcesErr(t, sources("type A extends B, lib.B {\n    k String\n}\ntype B extends A {\n    j String\n}\n"))
		wantCounts(t, res, map[diag.Code]int{diag.E_INHERIT_CYCLE: 1})
		first, _ := firstIssue(res, diag.E_INHERIT_CYCLE)
		assert.Len(t, first.Related(), 2, "one related location for each local link")
	})
	t.Run("a local type that extends an imported type of its name", func(t *testing.T) {
		t.Parallel()
		_, err := schema.LoadSourcesWithEntry(t.Context(), sources("type X extends lib.X {\n    id String primary\n}\n"),
			"main.yammm", schema.WithModuleRoot(t.TempDir()))
		require.NoError(t, err)
	})
}

func firstIssue(res diag.Result, code diag.Code) (diag.Issue, bool) {
	for issue := range res.Issues() {
		if issue.Code() == code {
			return issue, true
		}
	}
	return diag.Issue{}, false
}

// Removing either extends reference inside the cycle moves the conflict to a member, so a type below the
// cycle draws none. A definition from outside the cycle meets the cycle's below it whatever the edit, so
// that conflict is reported there.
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
		// Removing A's reference to B makes B meet both, which C does not reach. Removing B's makes A meet
		// both, so the cycle decides C's pair.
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
			assert.Equal(t, tt.want, codeCounts(loadStringErr(t, tt.source)))
		})
	}
}

// T reports a property or relation conflict under the cycle exactly when it reports it under every edit that
// removes one of the cycle's references. For invariants, whose own declaration replaces an inherited one, it
// may withhold a pair every edit leaves, never the other way.
func TestLoad_ACycleWithholdsOnlyWhatAnEditCanDecide(t *testing.T) {
	raceskip.Skip(t)
	t.Parallel()
	kinds := []struct {
		name  string
		code  diag.Code
		decl  [3]string
		pre   string
		exact bool
	}{
		{"properties", diag.E_PROPERTY_CONFLICT, [3]string{"", "x Integer", "x String"}, "", true},
		{"invariants", diag.E_INVARIANT_CONFLICT, [3]string{"", `n Integer ! "m" n > 1`, `n Integer ! "m" n > 2`}, "", false},
		{"relations", diag.E_RELATION_COLLISION, [3]string{"", "--> R (one) X", "--> R (one) Y"}, "type X { id String primary }\ntype Y { id String primary }\n", true},
	}
	for _, n := range []int{2, 3} {
		for _, k := range kinds {
			t.Run(fmt.Sprintf("%s in a cycle of %d", k.name, n), func(t *testing.T) {
				t.Parallel()
				reports := func(src string) bool {
					_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
						return schema.LoadString(t.Context(), src, "cycle.yammm", schema.WithWarnings(warn))
					})
					for issue := range res.Issues() {
						if issue.Code() == k.code && strings.Contains(issue.Message(), `type "T"`) {
							return true
						}
					}
					return false
				}
				names := []string{"A", "B", "C"}[:n]
				source := func(first bool, drop int, extra, decl []int, dd, ed int, below []string) string {
					var sb strings.Builder
					lowest := fmt.Sprintf("abstract type T extends %s { }\n", strings.Join(below, ", "))
					sb.WriteString("schema \"s\"\n")
					if first {
						sb.WriteString(lowest)
					}
					fmt.Fprintf(&sb, "%sabstract type D { %s }\nabstract type E { %s }\n", k.pre, k.decl[dd], k.decl[ed])
					for i, name := range names {
						var supers []string
						if i != drop {
							supers = append(supers, names[(i+1)%n])
						}
						if e := []string{"", "D", "E"}[extra[i]]; e != "" {
							supers = append(supers, e)
						}
						clause := ""
						if len(supers) > 0 {
							clause = " extends " + strings.Join(supers, ", ")
						}
						fmt.Fprintf(&sb, "abstract type %s%s { %s }\n", name, clause, k.decl[decl[i]])
					}
					if !first {
						sb.WriteString(lowest)
					}
					return sb.String()
				}
				// Two-type cycles take every combination. Three-type cycles fix the outside definitions apart
				// and leave E out of the members' clauses.
				extras, outside := 3, [][2]int{{1, 1}, {1, 2}, {2, 1}, {2, 2}}
				if n == 3 {
					extras, outside = 2, [][2]int{{1, 2}}
				}
				candidates := append(slices.Clone(names), "D", "E")
				extra, decl := make([]int, n), make([]int, n)
				var walk func(i int)
				walk = func(i int) {
					if i < n {
						for e := range extras {
							for d := range 3 {
								extra[i], decl[i] = e, d
								walk(i + 1)
							}
						}
						return
					}
					for mask := 1; mask < 1<<len(candidates); mask++ {
						if mask&(1<<n-1) == 0 {
							continue
						}
						var below []string
						for j, c := range candidates {
							if mask&(1<<j) != 0 {
								below = append(below, c)
							}
						}
						for _, o := range outside {
							cyclic := source(false, -1, extra, decl, o[0], o[1], below)
							every := true
							for drop := range n {
								every = every && reports(source(false, drop, extra, decl, o[0], o[1], below))
							}
							got := reports(cyclic)
							require.Equal(t, got, reports(source(true, -1, extra, decl, o[0], o[1], below)), "T's report turns on where T is declared:\n%s", cyclic)
							require.False(t, got && !every, "T reports a conflict an edit of the cycle removes:\n%s", cyclic)
							require.False(t, !got && every && k.exact, "T withholds a conflict every edit of the cycle leaves:\n%s", cyclic)
						}
					}
				}
				walk(0)
			})
		}
	}
}

// The rows are the nine pairs of kinds.
func TestExtends_ASupertypeIsAbstractOrOfTheSubtypesKind(t *testing.T) {
	t.Parallel()
	modifier := map[string]string{"abstract": "abstract ", "concrete": "", "part": "part "}
	refused := map[[2]string]bool{
		{"abstract", "concrete"}: true,
		{"abstract", "part"}:     true,
		{"concrete", "part"}:     true,
		{"part", "concrete"}:     true,
	}
	for _, sub := range []string{"abstract", "concrete", "part"} {
		for _, super := range []string{"abstract", "concrete", "part"} {
			t.Run(sub+" extends "+super, func(t *testing.T) {
				t.Parallel()
				body := fmt.Sprintf("%stype Base {\n\tid String primary\n}\n%stype Sub extends Base {\n\tn String\n}\n", modifier[super], modifier[sub])
				res := issuesOf(t, body)
				if !refused[[2]string{sub, super}] {
					assert.Empty(t, issueLines(res))
					return
				}
				assert.Equal(t, []string{
					fmt.Sprintf("E_INVALID_SUPERTYPE@5:%d %s type \"Sub\" extends %s type \"Base\": a supertype is abstract or of the subtype's own kind",
						len(modifier[sub])+18, sub, super),
				}, issueLines(res))
			})
		}
	}
}

func TestExtends_AnAbstractTypeDoesNotCarryAKindAcross(t *testing.T) {
	t.Parallel()
	res := issuesOf(t, `type Emp {
	id String primary
}
abstract type Mid extends Emp {
	m String
}
part type Line extends Mid {
	n String
}
`)
	wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_SUPERTYPE: 1})

	res = loadSourcesErr(t, map[string][]byte{
		"lib.yammm":  []byte("schema \"lib\"\npart type Wheel {\n\tpos String\n}\n"),
		"main.yammm": []byte("schema \"main\"\nimport \"./lib\" as lib\ntype Car extends lib.Wheel {\n\tvin String primary\n}\n"),
	})
	assert.Equal(t, []string{
		`E_INVALID_SUPERTYPE@3:18 concrete type "Car" extends part type "lib.Wheel": a supertype is abstract or of the subtype's own kind`,
	}, issueLines(res))
	for i := range res.Issues() {
		assert.Equal(t, 27, i.Span().End.Column, "the issue covers the qualified name")
	}
}

// A name that an earlier one already reached is judged too.
func TestExtends_EachRefusedNameInAClauseIsReported(t *testing.T) {
	t.Parallel()
	res := issuesOf(t, `type C {
	id String primary
}
type D extends C {
	d String
}
abstract type X extends D, C {
	x String
}
`)
	assert.Equal(t, []string{
		`E_INVALID_SUPERTYPE@8:25 abstract type "X" extends concrete type "D": a supertype is abstract or of the subtype's own kind`,
		`E_INVALID_SUPERTYPE@8:28 abstract type "X" extends concrete type "C": a supertype is abstract or of the subtype's own kind`,
	}, issueLines(res))
}

// A dropped supertype would strip the subtype of every inherited member with no issue.
func TestLoad_AQualifiedSupertypeMustResolve(t *testing.T) {
	t.Parallel()
	assert.Equal(t, []string{
		`E_UNKNOWN_TYPE@2:18 unknown type "nope.Base" in extends clause of type "Doc"`,
	}, issueLines(issuesOf(t, "type Doc extends nope.Base {\n\tid String primary\n}\n")))

	sources := func(super string) map[string][]byte {
		return map[string][]byte{
			"main.yammm": []byte("schema \"main\"\nimport \"base.yammm\" as base\ntype Doc extends " + super + " {\n\ttitle String\n}\n"),
			"base.yammm": []byte("schema \"base\"\nabstract type Entity {\n\tid String primary\n}\n"),
		}
	}
	assert.Equal(t, []string{
		`E_UNKNOWN_TYPE@3:18 unknown type "base.Missing" in extends clause of type "Doc"`,
	}, issueLines(loadSourcesErr(t, sources("base.Missing"))))

	// An import that fails defers the name it qualifies.
	wantCounts(t, loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte("schema \"main\"\nimport \"./ghost\" as other\ntype Doc extends other.Base { id String primary }"),
	}), map[diag.Code]int{diag.E_IMPORT_RESOLVE: 1})

	s, err := schema.LoadSourcesWithEntry(t.Context(), sources("base.Entity"), "main.yammm", schema.WithModuleRoot(t.TempDir()))
	require.NoError(t, err)
	assert.Equal(t, []string{"id", "title"}, slices.Sorted(slices.Values(memberNames(schemaType(t, s, "Doc").AllProperties()))))
}

// A reader must tell an imported ancestor from a local type of the same name.
func TestInheritance_ScopeAndOwnerAreTheDeclaringTypesIdentity(t *testing.T) {
	t.Parallel()
	s, res := loadMainAndLib(t, `abstract type Base { q String }
type T extends Base, lib.Base { id String primary }`, `type Y { id String primary }
abstract type Base {
	p String
	--> R (_:many) Y
}`)
	require.False(t, s.IsZero(), "%v", res)
	tt := schemaType(t, s, "T")
	localBase := schemaType(t, s, "Base")
	libBase, ok := s.ResolveTypeName("lib.Base")
	require.True(t, ok)
	assert.Equal(t, libBase.ID(), typeProperty(t, tt, "p").DeclaringScope().TypeID())
	assert.Equal(t, localBase.ID(), typeProperty(t, tt, "q").DeclaringScope().TypeID())
	r, ok := tt.Relation("R")
	require.True(t, ok)
	assert.Equal(t, libBase.ID(), r.OwnerID())
	assert.Equal(t, "lib.Base", schema.TagForm(s, r.OwnerID()))
}

// Completing a type reads each ancestor's members without allocating for the ancestor itself.
func TestLoad_AllocationsGrowLinearlyWithInheritanceDepth(t *testing.T) {
	raceskip.Skip(t)
	chain := func(n int) string {
		var b strings.Builder
		b.WriteString("schema \"main\"\nabstract type C0 {\n    x String\n}\n")
		for i := 1; i < n; i++ {
			fmt.Fprintf(&b, "abstract type C%d extends C%d {\n}\n", i, i-1)
		}
		fmt.Fprintf(&b, "type L extends C%d {\n    id String primary\n}\n", n-1)
		return b.String()
	}
	allocs := func(n int) float64 {
		src := chain(n)
		return testing.AllocsPerRun(3, func() {
			_, err := schema.LoadString(t.Context(), src, "main.yammm")
			require.NoError(t, err)
		})
	}
	a, b := allocs(200), allocs(400)
	assert.LessOrEqual(t, b, 2.5*a, "allocations for a chain of 400, against %v for 200", a)
}

// A chain n deep holds about n²/2 ancestors, so four times the depth may cost at most twice sixteen times the
// bytes. The test runs alone, since it reads the process's allocation count.
func TestLoad_ADeepExtendsChainCostsItsAncestry(t *testing.T) {
	allocated := func(n int) uint64 {
		var b strings.Builder
		b.WriteString("schema \"s\"\nabstract type T0 {\n\tid String primary\n\t! \"m\" id != \"\"\n}\n")
		for i := range n {
			fmt.Fprintf(&b, "abstract type T%d extends T%d {\n}\n", i+1, i)
		}
		fmt.Fprintf(&b, "type Leaf extends T%d {\n}\n", n)
		src := b.String()
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		_, err := schema.LoadString(t.Context(), src, "s.yammm")
		runtime.ReadMemStats(&after)
		require.NoError(t, err, "depth %d", n)
		return after.TotalAlloc - before.TotalAlloc
	}
	const depth, factor = 150, 4
	small, large := allocated(depth), allocated(depth*factor)
	assert.LessOrEqual(t, large, 2*factor*factor*small, "bytes at depth %d, against %d at depth %d", depth*factor, small, depth)
}
