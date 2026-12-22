package schema_test

import (
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/schema"
)

// relatedLines counts the related locations, by line, of the issues whose message names typeName.
func relatedLines(res diagnostic.Result, typeName string) map[int]int {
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
			res := loadErr(t, head+row.body)
			var got []string
			for i := range res.Issues() {
				assert.Equal(t, schema.E_INVARIANT_CONFLICT, i.Code(), i.Message())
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
				res := loadErr(t, src)
				wantCounts(t, res, map[diagnostic.Code]int{schema.E_INVARIANT_CONFLICT: 3})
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
	res := loadErr(t, `schema "s"
abstract type X { ! "m" 1 > 2 }
abstract type Y { ! "m" 1 > 3 }
abstract type Z { ! "m" 1 > 4 }
abstract type S extends X, Y { }
abstract type T extends S, Z { ! "m" 1 > 5 }
`)
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_INVARIANT_CONFLICT: 1})
}

func TestInvariant_ADefinitionEqualToTheKeptOneIsNoRival(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "s"
abstract type X1 { ! "m" 1 > 2 }
abstract type X2 { ! "m" 1 > 2 }
abstract type Y { ! "m" 1 > 3 }
abstract type Z { ! "m" 1 > 4 }
abstract type S extends X2, Y { }
abstract type A extends X1, S { }
abstract type T extends A, Z { }
`)
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_INVARIANT_CONFLICT: 2})
	assert.Equal(t, map[int]int{2: 1, 4: 1, 5: 1}, relatedLines(res, "T"))
}

func TestInvariant_ARivalOfARefusedLiteralIsNamed(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "s"
abstract type K { ! "m" 1 > 99999999999999999999 }
abstract type A { ! "m" 1 > 1 }
abstract type B { ! "m" 1 > 2 }
abstract type T extends K, A, B { }
`)
	assert.Equal(t, map[int]int{2: 1, 4: 1}, relatedLines(res, "T"))
}

func TestInvariant_ARivalReachedTwiceIsNamedOnce(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "main"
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
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_INVARIANT_CONFLICT: 1})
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
		var want map[diagnostic.Code]int
		if row.conflicts > 0 {
			want = map[diagnostic.Code]int{schema.E_INVARIANT_CONFLICT: row.conflicts}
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
		first, last := codeCounts(loadErr(t, "schema \"s\"\n"+below+types)), codeCounts(loadErr(t, "schema \"s\"\n"+types+below))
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
	const bExtendsA = "type B extends A {\n    k String primary\n}\n"
	const cExtendsA = "type C extends A {\n    j String primary\n}\n"
	const aExtendsA = "type A extends A {\n    id String primary\n}\n"
	const aExtendsB = "type A extends B {\n    id String primary\n}\n"
	tests := map[string]struct {
		body    string
		issues  int
		message string
		related []int
	}{
		"two types that each extend the first": {
			body: "type A extends B, C {\n    id String primary\n}\n" +
				bExtendsA +
				cExtendsA,
			issues:  1,
			message: "inheritance cycle detected: A -> B -> A",
			related: []int{2, 2, 5, 8},
		},
		"a type that extends itself": {
			body:    aExtendsA,
			issues:  1,
			message: "inheritance cycle detected: A -> A",
			related: []int{2},
		},
		"the shortest cycle through the first-declared type": {
			body: aExtendsB +
				"type B extends C, A {\n    k String primary\n}\n" +
				cExtendsA,
			issues:  1,
			message: "inheritance cycle detected: A -> B -> A",
			related: []int{2, 5, 5, 8},
		},
		"two groups": {
			body: aExtendsB +
				bExtendsA +
				"type C extends C {\n    j String primary\n}\n",
			issues:  2,
			message: "inheritance cycle detected: A -> B -> A",
			related: []int{2, 5},
		},
		"a member that extends a type outside its group": {
			body: "type A extends B, O {\n    id String primary\n}\n" +
				bExtendsA +
				"abstract type O {\n    o String\n}\n",
			issues:  1,
			message: "inheritance cycle detected: A -> B -> A",
			related: []int{2, 5},
		},
		"a group that reaches a self-cycle": {
			body: aExtendsA +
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
			wantCounts(t, res, map[diagnostic.Code]int{schema.E_INHERIT_CYCLE: tt.issues})
			first, ok := firstIssue(res, schema.E_INHERIT_CYCLE)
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
		wantCounts(t, res, map[diagnostic.Code]int{schema.E_INHERIT_CYCLE: 1})
		first, _ := firstIssue(res, schema.E_INHERIT_CYCLE)
		assert.Len(t, first.Related(), 2, "one related location for each local link")
	})
	t.Run("a local type that extends an imported type of its name", func(t *testing.T) {
		t.Parallel()
		_, err := schema.LoadSourcesWithEntry(t.Context(), sources("type X extends lib.X {\n    id String primary\n}\n"),
			"main.yammm", schema.WithModuleRoot(t.TempDir()))
		require.NoError(t, err)
	})
}

func firstIssue(res diagnostic.Result, code diagnostic.Code) (diagnostic.Issue, bool) {
	for issue := range res.Issues() {
		if issue.Code() == code {
			return issue, true
		}
	}
	return diagnostic.Issue{}, false
}

// Removing either extends reference inside the cycle moves the conflict to a member, so a type below the
// cycle draws none. A definition from outside the cycle meets the cycle's below it whatever the edit, so
// that conflict is reported there.
func TestLoad_AConflictACycleHoldsApartIsTheCycles(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, source string
		want         map[diagnostic.Code]int
	}{
		{"properties", `schema "s"
type A extends B { id String primary  x String }
type B extends A { x Integer }
type C extends A, B { }
`, map[diagnostic.Code]int{schema.E_INHERIT_CYCLE: 1}},
		{"invariants", `schema "s"
abstract type X1 { n Integer ! "m" n > 1 }
abstract type X2 { n Integer ! "m" n > 2 }
abstract type A extends B, X1 { }
abstract type B extends A, X2 { }
abstract type C extends A, B { }
`, map[diagnostic.Code]int{schema.E_INHERIT_CYCLE: 1}},
		{"relations", `schema "s"
type X { id String primary }
type Y { id String primary }
abstract type A extends B { --> R (one) X }
abstract type B extends A { --> R (one) Y }
type C extends A, B { id String primary }
`, map[diagnostic.Code]int{schema.E_INHERIT_CYCLE: 1}},
		{"a definition from outside the cycle", `schema "s"
type A extends B { id String primary  x String }
type B extends A { }
abstract type X { x Integer }
type C extends A, X { }
`, map[diagnostic.Code]int{schema.E_INHERIT_CYCLE: 1, schema.E_PROPERTY_CONFLICT: 1}},
		// Removing A's reference to B makes B meet both, which C does not reach. Removing B's makes A meet
		// both, so the cycle decides C's pair.
		{"properties the type below also reaches outside the cycle", `schema "s"
abstract type D { x Integer }
abstract type E { x String }
abstract type A extends B, D { }
abstract type B extends A, E { }
abstract type C extends D, E, A { }
`, map[diagnostic.Code]int{schema.E_INHERIT_CYCLE: 1}},
		{"invariants the type below also reaches outside the cycle", `schema "s"
abstract type X1 { n Integer ! "m" n > 1 }
abstract type X2 { n Integer ! "m" n > 2 }
abstract type A extends B, X1 { }
abstract type B extends A, X2 { }
abstract type C extends X1, X2, A { }
`, map[diagnostic.Code]int{schema.E_INHERIT_CYCLE: 1}},
		{"relations the type below also reaches outside the cycle", `schema "s"
type X { id String primary }
type Y { id String primary }
abstract type D { --> R (one) X }
abstract type E { --> R (one) Y }
abstract type A extends B, D { }
abstract type B extends A, E { }
type C extends D, E, A { id String primary }
`, map[diagnostic.Code]int{schema.E_INHERIT_CYCLE: 1}},
		{"a type below both members and both outside supertypes", `schema "s"
abstract type D { x Integer }
abstract type E { x String }
abstract type M1 extends M2, D { }
abstract type M2 extends M1, E { }
abstract type T extends M1, M2, D, E { }
`, map[diagnostic.Code]int{schema.E_INHERIT_CYCLE: 1}},
		{"an invariant an outside supertype replaces", `schema "s"
abstract type P1 { n Integer ! "m" n > 1 }
abstract type P2 { n Integer ! "m" n > 2 }
abstract type Z { n Integer ! "m" n > 1 }
abstract type W extends Z { ! "m" n > 2 }
abstract type M1 extends M2, P1 { }
abstract type M2 extends M1, P2 { }
abstract type T extends M1, M2, W { }
`, map[diagnostic.Code]int{schema.E_INHERIT_CYCLE: 1}},
		{"a pair two cycles each hold apart", `schema "s"
type X { id String primary }
type Y { id String primary }
abstract type A1 extends A2 { --> R (one) X }
abstract type A2 extends A1 { --> R (one) Y }
abstract type B1 extends B2 { --> R (one) X }
abstract type B2 extends B1 { --> R (one) Y }
type T extends A1, A2, B1, B2 { id String primary }
`, map[diagnostic.Code]int{schema.E_INHERIT_CYCLE: 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, codeCounts(loadErr(t, tt.source)))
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
		code  diagnostic.Code
		decl  [3]string
		pre   string
		exact bool
	}{
		{"properties", schema.E_PROPERTY_CONFLICT, [3]string{"", "x Integer", "x String"}, "", true},
		{"invariants", schema.E_INVARIANT_CONFLICT, [3]string{"", `n Integer ! "m" n > 1`, `n Integer ! "m" n > 2`}, "", false},
		{"relations", schema.E_RELATION_COLLISION, [3]string{"", "--> R (one) X", "--> R (one) Y"}, "type X { id String primary }\ntype Y { id String primary }\n", true},
	}
	for _, n := range []int{2, 3} {
		for _, k := range kinds {
			t.Run(fmt.Sprintf("%s in a cycle of %d", k.name, n), func(t *testing.T) {
				t.Parallel()
				reports := func(src string) bool {
					_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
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
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_INVALID_SUPERTYPE: 1})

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
	}), map[diagnostic.Code]int{schema.E_IMPORT_RESOLVE: 1})

	s, err := schema.LoadSourcesWithEntry(t.Context(), sources("base.Entity"), "main.yammm", schema.WithModuleRoot(t.TempDir()))
	require.NoError(t, err)
	assert.Equal(t, []string{"id", "title"}, slices.Sorted(slices.Values(memberNames(schemaType(t, s, "Doc").AllProperties()))))
}

// A reader must tell an imported ancestor from a local type of the same name.
func TestInheritance_ScopeAndOwnerAreTheDeclaringTypesIdentity(t *testing.T) {
	t.Parallel()
	s, res := loadWithLib(t, "import \"./lib.yammm\" as lib\n"+`abstract type Base { q String }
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

func permutations(names []string) [][]string {
	if len(names) <= 1 {
		return [][]string{append([]string(nil), names...)}
	}
	var out [][]string
	for i, first := range names {
		rest := make([]string, 0, len(names)-1)
		rest = append(rest, names[:i]...)
		rest = append(rest, names[i+1:]...)
		for _, p := range permutations(rest) {
			out = append(out, append([]string{first}, p...))
		}
	}
	return out
}

// An undeclared property is the inherited definition that narrows every other, and with none the load fails.
// A type's own definition must narrow every inherited one.
func TestInheritance_TheNarrowestDefinitionIsThePropertyInEveryOrder(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name  string
		decls []string // one inherited definition of x a mixin, M0 onwards
		own   string   // T's own definition of x, or ""
		want  string   // the merged x's constraint, or "" for E_PROPERTY_CONFLICT
		req   bool     // whether the merged x is required
	}{
		{"three Integer ranges", []string{"Integer[0, 10]", "Integer[5, 20]", "Integer[6, 8]"}, "", "Integer[6, 8]", false},
		{"three Enums", []string{`Enum["a", "b", "c"]`, `Enum["b", "c", "d"]`, `Enum["b", "c"]`}, "", `Enum["b", "c"]`, false},
		{"ranges and required", []string{"Integer[0, 10] required", "Integer[2, 5]", "Integer[3, 4] required"}, "", "Integer[3, 4]", true},
		{"a required range and an optional one inside it", []string{"Integer[0, 10] required", "Integer[2, 5]"}, "", "", false},
		{"two overlapping ranges", []string{"Integer[0, 10]", "Integer[5, 20]"}, "", "", false},
		{"two equal definitions and a wider one", []string{"String[1, 9]", "String[1, 9]", "String"}, "", "String[1, 9]", false},
		{"an own range inside both", []string{"Integer[0, 10]", "Integer[5, 20]"}, "Integer[6, 8]", "Integer[6, 8]", false},
		{"an own range wider than one", []string{"Integer[6, 8]", "Integer[5, 20]"}, "Integer[0, 10]", "", false},
		{"Integer against Float", []string{"Integer", "Float"}, "", "", false},
		{"primary against required", []string{"String primary", "String required"}, "", "", false},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			var src strings.Builder
			src.WriteString("schema \"s\"\n")
			names := make([]string, len(row.decls))
			for i, d := range row.decls {
				names[i] = fmt.Sprintf("M%d", i)
				fmt.Fprintf(&src, "abstract type %s {\n\tx %s\n}\n", names[i], d)
			}
			for _, order := range permutations(names) {
				body := "\tid String primary\n"
				if row.own != "" {
					body += "\tx " + row.own + "\n"
				}
				text := src.String() + "type T extends " + strings.Join(order, ", ") + " {\n" + body + "}\n"
				s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
					return schema.LoadString(t.Context(), text, "s.yammm", schema.WithWarnings(warn))
				})
				if row.want == "" {
					assert.Equal(t, map[diagnostic.Code]int{schema.E_PROPERTY_CONFLICT: 1}, codeCounts(res), "extends %v", order)
					continue
				}
				if !assert.False(t, s.IsZero(), "extends %v: %v", order, res) {
					continue
				}
				x := typeProperty(t, schemaType(t, s, "T"), "x")
				assert.Equal(t, row.want, x.Constraint().String(), "extends %v", order)
				assert.Equal(t, row.req, x.IsRequired(), "extends %v", order)
			}
		})
	}
}

// The conflict is one issue however many definitions disagree.
func TestInheritance_OneConflictPerTypeAndPropertyInEveryOrder(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name    string
		mixins  string
		extends []string
		own     string
	}{
		{"three kinds", "abstract type A { x String }\nabstract type B { x Integer }\nabstract type D { x Boolean }\n", []string{"A", "B", "D"}, ""},
		{"three disjoint Enums", "abstract type A { x Enum[\"a\", \"b\"] }\nabstract type B { x Enum[\"c\", \"d\"] }\nabstract type D { x Enum[\"e\", \"f\"] }\n", []string{"A", "B", "D"}, ""},
		{"crossed chains", "abstract type MS1 { x Integer[0,50] }\nabstract type MP1 { x Integer[40,90] }\nabstract type MS2 { x Integer[40,50] }\nabstract type MP2 { x Integer[0,30] }\n", []string{"MS1", "MP1", "MS2", "MP2"}, ""},
		{"a butterfly", "abstract type A1 { x String[0,20] }\nabstract type A2 { x String[5,10] }\nabstract type B1 { x String required }\nabstract type B2 { x String[1,3] required }\n", []string{"A1", "A2", "B1", "B2"}, "\tx Integer\n"},
		{"own wider than two disjoint ranges", "abstract type M1 { x Integer[0,10] }\nabstract type M2 { x Integer[20,30] }\n", []string{"M1", "M2"}, "\tx Integer[0,100]\n"},
		{"a narrowing chain on each side", "abstract type Wide { x String }\nabstract type WideN extends Wide { x String required }\nabstract type Other { x Integer }\nabstract type OtherN extends Other { x Integer required }\n", []string{"Wide", "WideN", "Other", "OtherN"}, ""},
		{"one definition through both arms of a diamond", "abstract type Base { x Integer }\nabstract type P1 extends Base { p1 String }\nabstract type P2 extends Base { p2 String }\nabstract type Wide { x String }\n", []string{"Wide", "P1", "P2"}, ""},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			for _, order := range permutations(row.extends) {
				res := loadErr(t, "schema \"s\"\n"+row.mixins+"type T extends "+strings.Join(order, ", ")+" {\n\tid String primary\n"+row.own+"}\n")
				wantCounts(t, res, map[diagnostic.Code]int{schema.E_PROPERTY_CONFLICT: 1})
			}
		})
	}
}

// With no own definition, the conflict names every inherited one, in linearization order, and two of them in
// its message. With an own definition, it names that and each inherited one it does not narrow.
func TestInheritance_AConflictNamesItsDefinitions(t *testing.T) {
	t.Parallel()
	const mixins = `schema "s"
abstract type M1 { x Integer[0,50] }
abstract type M2 { x Integer[0,40] }
abstract type M3 { x Integer[60,90] }
abstract type M4 { x Integer[70,80] }
`
	assert.Equal(t, []string{
		`E_PROPERTY_CONFLICT@6:1 type "T" inherits definitions of property "x" from M2 and M3, and neither narrows the other; definition declared here@2:20; definition declared here@3:20; definition declared here@4:20; definition declared here@5:20`,
	}, issueLines(loadErr(t, mixins+"type T extends M1, M2, M3, M4 { id String primary }\n")))
	assert.Equal(t, []string{
		`E_PROPERTY_CONFLICT@6:1 type "T" declares property "x", which does not narrow its definition from M2; the type's own definition@8:2; inherited definition it does not narrow@3:20; inherited definition it does not narrow@4:20; inherited definition it does not narrow@5:20`,
	}, issueLines(loadErr(t, mixins+"type T extends M1, M2, M3, M4 {\n\tid String primary\n\tx Integer[0,45]\n}\n")))
	assert.Equal(t, []string{
		`E_PROPERTY_CONFLICT@6:1 type "T" inherits definitions of property "x" from M4 and M2, and neither narrows the other; definition declared here@5:20; definition declared here@4:20; definition declared here@3:20; definition declared here@2:20`,
	}, issueLines(loadErr(t, mixins+"type T extends M4, M3, M2, M1 { id String primary }\n")))
}

// A rule that judges the property's kind defers to the unknown type's own issue.
func TestInheritance_AnUnknownDefinitionAnswersAlikeInEveryOrder(t *testing.T) {
	t.Parallel()
	for _, order := range []string{"A, B", "B, A"} {
		res := loadErr(t, `schema "s"
abstract type A { x Nope }
abstract type B { x Vector[3] }
type T extends `+order+` {
	id String primary
	@@index(x)
}
`)
		wantCounts(t, res, map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1})
	}
}

// The subtype holds its supertype's record, with its documentation, scope and datatype.
func TestInheritance_ARedeclarationStandsInPlaceOfWhatItRedeclares(t *testing.T) {
	t.Parallel()
	s := loadOK(t, `schema "s"
type D = Integer[0, 10]
abstract type G {
	/* the grandparent's */
	x Integer[0, 10]
}
abstract type P extends G {
	/* the parent's */
	x D
}
type C extends P {
	id String primary
}
`)
	x := typeProperty(t, schemaType(t, s, "C"), "x")
	assert.Equal(t, "the parent's", x.Documentation())
	assert.Equal(t, schemaType(t, s, "P").ID(), x.DeclaringScope().TypeID())
	assert.Equal(t, "D", x.DataTypeRef().Name())
}

const target = typeTSpaced

const abstractRelationsAB = "abstract type A {\n    --> R (one) Nope\n}\nabstract type B {\n    --> R (many) T\n}\n"

const typesUV = "type U {\n    id String primary\n}\ntype V {\n    id String primary\n}\n"

// A part that every resolution leaves apart, such as another kind, a bound, a key status or a multiplicity,
// decides the verdict. The conflict is then reported beside the unknown type's own issue.
func TestLoad_AnUnknownPartWithholdsOnlyTheVerdictItDecides(t *testing.T) {
	t.Parallel()
	const pWithX = "abstract type P {\n    x Integer\n}\n"
	const cExtendsPWithX = "type C extends P {\n    id String primary\n    x Nope\n}\n"
	const abUnknownListX = "abstract type A {\n    x List<Nope>\n}\nabstract type B {\n    x Integer\n}\n"
	const cExtendsAB = "type C extends A, B {\n    id String primary\n}\n"
	const cExtendsPWithR = "type C extends P {\n    id String primary\n    --> R (one) Nope\n}\n"
	const pWithEdgeR = "abstract type P {\n    --> R (one) T { w Integer required }\n}\n"
	const abUnknownListRanges = "abstract type A {\n    x List<Nope>[1, 5]\n}\nabstract type B {\n    x List<Nope>[10, _]\n}\n"
	const dWithListX = "abstract type D {\n    x List<String>\n}\n"
	const cExtendsDAB = "type C extends D, A, B {\n    id String primary\n}\n"
	const cExtendsABD = "type C extends A, B, D {\n    id String primary\n}\n"
	const exRelations = "abstract type E {\n    --> R (one) V\n}\nabstract type X {\n    --> R (one) Nope\n}\n"
	const cExtendsADEX = "type C extends A, D, E, X {\n    id String primary\n}\n"
	const abRelations = "abstract type A {\n    --> R (one) Nope\n}\nabstract type B {\n    --> R (one) T\n}\n"
	tests := map[string]struct {
		body string
		want map[diagnostic.Code]int
	}{
		"a List of an unknown element against an Integer": {
			body: pWithX +
				"type C extends P {\n    id String primary\n    x List<Nope>\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"an Integer against a List of an unknown element": {
			body: "abstract type P {\n    x List<Nope>\n}\n" +
				"type C extends P {\n    id String primary\n    x Integer\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"List bounds no element could reconcile": {
			body: "abstract type P {\n    x List<String>[10, _]\n}\n" +
				"type C extends P {\n    id String primary\n    x List<Nope>[0, 5]\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a nested List of another kind": {
			body: "abstract type P {\n    x List<List<Nope>>\n}\n" +
				"type C extends P {\n    id String primary\n    x List<String>\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"an unknown type made optional where it was required": {
			body: "abstract type P {\n    x Nope required\n}\n" +
				cExtendsPWithX,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 2, schema.E_PROPERTY_CONFLICT: 1},
		},
		"an unknown type against another kind in two parents": {
			body: abUnknownListX +
				cExtendsAB,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"an unknown type against another kind in two parents, the other order": {
			body: abUnknownListX +
				"type C extends B, A {\n    id String primary\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"two unknown elements whose bounds no element could reconcile": {
			body: "abstract type A {\n    x List<Nope>[0, 5]\n}\nabstract type B {\n    x List<Nope>[10, _]\n}\n" +
				cExtendsAB,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 2, schema.E_PROPERTY_CONFLICT: 1},
		},
		"an unknown target against another multiplicity": {
			body: target + "abstract type P {\n    --> R (many) T\n}\n" +
				cExtendsPWithR,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_RELATION_COLLISION: 1},
		},
		"an unknown target against another multiplicity in two parents": {
			body: target + abstractRelationsAB +
				cExtendsAB,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_RELATION_COLLISION: 1},
		},
		"an edge property of unknown type made optional where it was required": {
			body: target + pWithEdgeR +
				"type C extends P {\n    id String primary\n    --> R (one) T { w Nope }\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_RELATION_COLLISION: 1},
		},
		"an unknown type that is a key where the other is not": {
			body: pWithX +
				"type C extends P {\n    id String primary\n    x Nope primary\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"two unknown elements apart, beside a decided definition": {
			body: abUnknownListRanges +
				dWithListX +
				cExtendsDAB,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 2, schema.E_PROPERTY_CONFLICT: 1},
		},
		"two unknown elements apart, beside a decided definition, the other order": {
			body: abUnknownListRanges +
				dWithListX +
				cExtendsABD,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 2, schema.E_PROPERTY_CONFLICT: 1},
		},
		"an unknown target against another multiplicity of one optionality": {
			body: target + "abstract type P {\n    --> R (one:many) T\n}\n" +
				cExtendsPWithR,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_RELATION_COLLISION: 1},
		},
		"an unknown target against another optionality of one multiplicity": {
			body: target + "abstract type P {\n    --> R (_:one) T\n}\n" +
				cExtendsPWithR,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_RELATION_COLLISION: 1},
		},
		"an unknown target that could equal two rival groups": {
			body: target + typesUV +
				"abstract type A {\n    --> R (one) T\n}\nabstract type D {\n    --> R (one) U\n}\n" +
				exRelations +
				cExtendsADEX,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_RELATION_COLLISION: 2},
		},
		"an unknown target that could equal two rival groups, one with an edge property": {
			body: target + typesUV +
				"abstract type A {\n    --> R (one) T { w Integer }\n}\nabstract type D {\n    --> R (one) U\n}\n" +
				exRelations +
				cExtendsADEX,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_RELATION_COLLISION: 2},
		},
		"an edge property of another kind, of unknown element": {
			body: target + "abstract type P {\n    --> R (one) T { w Integer }\n}\n" +
				"type C extends P {\n    id String primary\n    --> R (one) T { w List<Nope> }\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_INVALID_EDGE_PROPERTY_TYPE: 1, schema.E_RELATION_COLLISION: 1},
		},
		"a known pair apart beside an unknown type, read by an invariant": {
			body: "abstract type A {\n    x String\n}\nabstract type B {\n    x Integer\n}\nabstract type D {\n    x Nope\n}\n" +
				"type C extends A, B, D {\n    id String primary\n    ! \"k\" x + 1 > 0\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"withheld: an unknown type that could narrow": {
			body: "abstract type P {\n    x Integer[0, 5]\n}\n" +
				cExtendsPWithX,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1},
		},
		"withheld: an unknown element whose bounds narrow": {
			body: "abstract type P {\n    x List<String>[0, 10]\n}\n" +
				"type C extends P {\n    id String primary\n    x List<Nope>[1, 5]\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1},
		},
		"withheld: an unknown type beside a parent it could narrow": {
			body: "abstract type A {\n    x Nope\n}\nabstract type B {\n    x Integer\n}\n" +
				cExtendsAB,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1},
		},
		"withheld: an edge property of unknown type": {
			body: target + pWithEdgeR +
				"type C extends P {\n    id String primary\n    --> R (one) T { w Nope required }\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1},
		},
		"withheld: an unknown target of one multiplicity": {
			body: target + "abstract type P {\n    --> R (one) T\n}\n" +
				cExtendsPWithR,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1},
		},
		"withheld: an unknown target in two parents, in either order": {
			body: target + abRelations +
				"abstract type D {\n    --> R (one) T\n}\n" +
				cExtendsDAB,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1},
		},
		"a known pair beside an unknown target": {
			body: target + "type U {\n    id String primary\n}\n" +
				abRelations +
				"abstract type D {\n    --> R (one) U\n}\n" +
				cExtendsABD,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_RELATION_COLLISION: 1},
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

// A collision names the first decided definition and the undecided one, in either order of the extends
// clause. A conflict beside a refused argument names a pair neither of which could narrow the other.
func TestLoad_AVerdictBesideAnUndecidedDefinitionNamesACertainPair(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		body string
		code diagnostic.Code
		pair [2]string
	}{
		"an unknown target beside another edge-property set": {
			body: target + "abstract type A {\n    --> R (one) Nope\n}\nabstract type B {\n    --> R (one) T { w Integer }\n}\n" +
				"type C extends %s {\n    id String primary\n}\n",
			code: schema.E_RELATION_COLLISION,
			pair: [2]string{"B", "A"},
		},
		"a refused bound beside a definition of another kind": {
			body: "abstract type A {\n    x Integer[9223372036854775808, 2]\n}\nabstract type B {\n    x Integer[0, 3]\n}\n" +
				"abstract type K {\n    x String\n}\ntype C extends %s, K {\n    id String primary\n}\n",
			code: schema.E_PROPERTY_CONFLICT,
			pair: [2]string{"B", "K"},
		},
	}
	for name, tt := range tests {
		for _, order := range []string{"A, B", "B, A"} {
			t.Run(name+", extends "+order, func(t *testing.T) {
				t.Parallel()
				res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte("schema \"main\"\n" + fmt.Sprintf(tt.body, order))})
				issue, ok := firstIssue(res, tt.code)
				require.True(t, ok, "no %s", tt.code)
				assert.Contains(t, issue.Message(), "from "+tt.pair[0]+" and "+tt.pair[1])
			})
		}
	}
}

// A descendant that adds a rival definition judges the member again. One that inherits no definition its
// direct supertype did not already fail on draws nothing.
func TestLoad_AnInheritedConflictIsReportedWhereItForms(t *testing.T) {
	t.Parallel()
	const mnAbstract = "abstract type M extends A, B {\n}\nabstract type N extends M {\n}\n"
	const zRelatesZ2 = "abstract type Z {\n    p String\n    --> R (one) Z2\n}\ntype Z2 {\n    id String primary\n}\n"
	const nExtendsM = "type N extends M {\n    id String primary\n}\n"
	const abConflictingP = "abstract type A {\n    p Integer\n}\nabstract type B {\n    p String\n}\n"
	const mUnknownPAndN1 = "abstract type M extends A, B {\n    p Nope\n}\ntype N1 extends M {\n    id String primary\n}\n"
	const n2ExtendsM = "type N2 extends M {\n    id String primary\n}\n"
	const mExtendsABUnknownX = "type M extends A, B {\n    id String primary\n    x Nope\n}\n"
	const abIntegerRanges = "abstract type A {\n    x Integer[1, 5]\n}\nabstract type B {\n    x Integer[10, 20]\n}\n"
	const mExtendsAB = "abstract type M extends A, B {\n}\n"
	const mixins = "abstract type A {\n    p Integer[0, 5]\n    --> R (one) T\n}\n" +
		"abstract type B {\n    p Integer[10, 20]\n    --> R (many) T\n}\n" + target
	tests := map[string]struct {
		body string
		want map[diagnostic.Code]int
		at   []string
	}{
		"a chain below the type that formed it": {
			body: mixins + mnAbstract +
				"type O extends N {\n    id String primary\n}\n",
			want: map[diagnostic.Code]int{schema.E_PROPERTY_CONFLICT: 1, schema.E_RELATION_COLLISION: 1},
			at:   []string{"M", "M"},
		},
		"a descendant that reaches it through two supertypes": {
			body: mixins + mnAbstract +
				"type O extends M, N {\n    id String primary\n}\n",
			want: map[diagnostic.Code]int{schema.E_PROPERTY_CONFLICT: 1, schema.E_RELATION_COLLISION: 1},
			at:   []string{"M", "M"},
		},
		"a descendant that adds a rival": {
			body: mixins + zRelatesZ2 +
				"abstract type M extends A, B {\n}\ntype N extends M, Z {\n    id String primary\n}\n",
			want: map[diagnostic.Code]int{schema.E_PROPERTY_CONFLICT: 2, schema.E_RELATION_COLLISION: 3},
			at:   []string{"M", "M", "N", "N", "N"},
		},
		"a descendant that adds a rival, the other order": {
			body: mixins + zRelatesZ2 +
				"abstract type M extends A, B {\n}\ntype N extends Z, M {\n    id String primary\n}\n",
			want: map[diagnostic.Code]int{schema.E_PROPERTY_CONFLICT: 2, schema.E_RELATION_COLLISION: 3},
			at:   []string{"M", "M", "N", "N", "N"},
		},
		"an own declaration that does not narrow, then a descendant": {
			body: "abstract type A {\n    p Integer[0, 5]\n}\nabstract type M extends A {\n    p Integer[10, 20]\n}\n" +
				nExtendsM,
			want: map[diagnostic.Code]int{schema.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"an own relation that collides, then a descendant": {
			body: target + "abstract type A {\n    --> R (one) T\n}\nabstract type M extends A {\n    --> R (many) T\n}\n" +
				nExtendsM,
			want: map[diagnostic.Code]int{schema.E_RELATION_COLLISION: 1},
			at:   []string{"M"},
		},
		"an unresolved target, then a chain": {
			body: target + abstractRelationsAB +
				"abstract type M extends A, B {\n}\nabstract type N extends M {\n}\ntype O extends N {\n    id String primary\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_RELATION_COLLISION: 1},
			at:   []string{"M"},
		},
		"an own declaration of unknown type over two kinds, then two subtypes": {
			body: abConflictingP +
				mUnknownPAndN1 +
				n2ExtendsM,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"an own declaration of unknown type over List lengths that share none": {
			body: "abstract type A {\n    p List<String>[1, 2]\n}\nabstract type B {\n    p List<String>[5, 6]\n}\n" +
				"type M extends A, B {\n    id String primary\n    p Nope\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"an own declaration of unknown type below the type that formed it": {
			body: abConflictingP +
				"abstract type X extends A, B {\n}\ntype M extends X {\n    id String primary\n    p Nope\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_PROPERTY_CONFLICT: 1},
			at:   []string{"X"},
		},
		"own declarations of unknown type at two levels, then a new rival": {
			body: abConflictingP +
				"abstract type X extends A, B {\n    p Nope\n}\nabstract type Y {\n    p Boolean\n}\n" +
				"type M extends X, Y {\n    id String primary\n    p Nope\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 2, schema.E_PROPERTY_CONFLICT: 2},
			at:   []string{"M", "X"},
		},
		"an own declaration of unknown type over String lengths that share none": {
			body: "abstract type A {\n    x String[1, 5]\n}\nabstract type B {\n    x String[10, 20]\n}\n" +
				mExtendsABUnknownX,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"an own declaration of unknown type over Integer ranges that share none": {
			body: abIntegerRanges +
				mExtendsABUnknownX,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"an own declaration of unknown type over Integer ranges that share none, the higher first": {
			body: "abstract type A {\n    x Integer[10, 20]\n}\nabstract type B {\n    x Integer[1, 5]\n}\n" +
				mExtendsABUnknownX,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"an own declaration of unknown type over Lists of two element kinds": {
			body: "abstract type A {\n    x List<String>\n}\nabstract type B {\n    x List<Integer>\n}\n" +
				mExtendsABUnknownX,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"an own declaration of unknown type over Float ranges that share none": {
			body: "abstract type A {\n    x Float[0.5, 1.5]\n}\nabstract type B {\n    x Float[2.5, 3.5]\n}\n" +
				mExtendsABUnknownX,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"an own declaration of unknown type over Enum sets that share none": {
			body: "abstract type A {\n    x Enum[\"a\", \"b\"]\n}\nabstract type B {\n    x Enum[\"c\", \"d\"]\n}\n" +
				mExtendsABUnknownX,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"an own declaration of unknown type over two Vector dimensions": {
			body: "abstract type A {\n    x Vector[3]\n}\nabstract type B {\n    x Vector[4]\n}\n" +
				mExtendsABUnknownX,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"withheld: an own declaration of unknown type over Integer ranges that share a value": {
			body: "abstract type A {\n    x Integer[1, 5]\n}\nabstract type B {\n    x Integer[5, 20]\n}\n" +
				mExtendsABUnknownX,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1},
		},
		"withheld: an own declaration of unknown type over Enum sets that share a value": {
			body: "abstract type A {\n    x Enum[\"a\", \"b\"]\n}\nabstract type B {\n    x Enum[\"b\", \"c\"]\n}\n" +
				mExtendsABUnknownX,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1},
		},
		"withheld: an own declaration of unknown type over two equal inverted Lists": {
			body: "abstract type A {\n    x List<String>[5, 2]\n}\nabstract type B {\n    x List<String>[5, 2]\n}\n" +
				mExtendsABUnknownX,
			want: map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 2, schema.E_UNKNOWN_TYPE: 1},
		},
		"withheld: an own declaration of unknown type over an inverted List": {
			body: "abstract type A {\n    x List<String>[5, 2]\n}\nabstract type B {\n    x List<String>[3, 4]\n}\n" +
				mExtendsABUnknownX,
			want: map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_UNKNOWN_TYPE: 1},
		},
		"an own refused argument over Integer ranges that share none, then a subtype": {
			body: abIntegerRanges +
				"abstract type M extends A, B {\n    x Integer[99999999999999999999, _]\n}\ntype C extends M {\n    id String primary\n}\n",
			want: map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"an own refused argument over List lengths that share none, on an annotated definition": {
			body: "abstract type A {\n    x List<Integer>[1, 2] @writeOnce\n}\nabstract type B {\n    x List<Integer>[5, 6]\n}\n" +
				"type M extends A, B {\n    id String primary\n    x List<Integer>[99999999999999999999, 99999999999999999999]\n}\n",
			want: map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 2, schema.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"an own declaration of unknown type over a definition that lost an argument, apart by the bound it kept": {
			body: "abstract type A {\n    x Integer[99999999999999999999, 5]\n}\nabstract type B {\n    x Integer[10, 20]\n}\n" +
				mExtendsABUnknownX,
			want: map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_UNKNOWN_TYPE: 1, schema.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"withheld: an own declaration of unknown type over a definition that lost an argument, sharing values by the bound it kept": {
			body: "abstract type A {\n    x Integer[99999999999999999999, 15]\n}\nabstract type B {\n    x Integer[10, 20]\n}\n" +
				mExtendsABUnknownX,
			want: map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_UNKNOWN_TYPE: 1},
		},
		"withheld: an own declaration of unknown type over Enums, one that lost a value": {
			body: "abstract type A {\n    x Enum[\"a\", \"b\", \"b\"]\n}\nabstract type B {\n    x Enum[\"c\", \"d\"]\n}\n" +
				mExtendsABUnknownX,
			want: map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_UNKNOWN_TYPE: 1},
		},
		"an own declaration of unknown type over Lists of disjoint Enums, one with a length refused": {
			body: "abstract type A {\n    x List<Enum[\"a\", \"b\"]>[99999999999999999999, _]\n}\nabstract type B {\n    x List<Enum[\"c\", \"d\"]>\n}\n" +
				mExtendsABUnknownX,
			want: map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_UNKNOWN_TYPE: 1, schema.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"an own declaration of unknown type over Lists of two Vector dimensions, one with a length refused": {
			body: "abstract type A {\n    x List<Vector[3]>[99999999999999999999, _]\n}\nabstract type B {\n    x List<Vector[4]>\n}\n" +
				"type M extends B, A {\n    id String primary\n    x Nope\n}\n",
			want: map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_UNKNOWN_TYPE: 1, schema.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"withheld: an own declaration of unknown type over Vectors, one whose dimension was refused": {
			body: "abstract type A {\n    x Vector[0]\n}\nabstract type B {\n    x Vector[3]\n}\n" +
				mExtendsABUnknownX,
			want: map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_UNKNOWN_TYPE: 1},
		},
		"an own declaration of unknown type over a definition that lost an argument, and another kind": {
			body: "abstract type A {\n    x Integer[99999999999999999999, 5]\n}\nabstract type B {\n    x String\n}\n" +
				mExtendsABUnknownX,
			want: map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_UNKNOWN_TYPE: 1, schema.E_PROPERTY_CONFLICT: 1},
			at:   []string{"M"},
		},
		"withheld: an own declaration of unknown type that could narrow both, then two subtypes": {
			body: "abstract type A {\n    p Integer[0, 10]\n}\nabstract type B {\n    p Integer[5, 20]\n}\n" +
				mUnknownPAndN1 +
				n2ExtendsM,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1},
		},
		"withheld: an own declaration of unknown type over List lengths that overlap": {
			body: "abstract type A {\n    p List<String>[1, 5]\n}\nabstract type B {\n    p List<String>[3, 8]\n}\n" +
				"type M extends A, B {\n    id String primary\n    p List<Nope>[3, 5]\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1},
		},
		"a descendant that re-declares a relation as a twin of a failed one": {
			body: mixins + mExtendsAB +
				"type N extends M {\n    id String primary\n    --> R (one) T\n}\n",
			want: map[diagnostic.Code]int{schema.E_PROPERTY_CONFLICT: 1, schema.E_RELATION_COLLISION: 2},
			at:   []string{"M", "M", "N"},
		},
		"a descendant that re-declares the member reports its own verdict": {
			body: mixins + mExtendsAB +
				"type N extends M {\n    id String primary\n    p Integer[30, 40]\n}\n",
			want: map[diagnostic.Code]int{schema.E_PROPERTY_CONFLICT: 2, schema.E_RELATION_COLLISION: 1},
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
				if c := issue.Code(); c == schema.E_PROPERTY_CONFLICT || c == schema.E_RELATION_COLLISION {
					at = append(at, typeNamed(issue.Message()))
				}
			}
			slices.Sort(at)
			assert.Equal(t, tt.at, at)
		})
	}
}

// A definition undecided against every other, or a twin of one the supertype already failed on, forms no new
// conflict.
func TestLoad_ADefinitionReachedBelowAConflictFormsOnlyANewOne(t *testing.T) {
	t.Parallel()
	const targets = target + typesUV +
		"abstract type A {\n    x Integer[0, 5]\n    --> R (one) T\n}\n" +
		"abstract type B {\n    x Integer[3, 10]\n    --> R (one) U\n}\n" +
		"abstract type C extends A, B {\n}\n"
	tests := map[string]struct {
		f    string
		want map[diagnostic.Code]int
		at   []string
		// atD is the pair D's property conflict names, in either order. It is never the pair C already
		// reported.
		atD [2]string
	}{
		"an undecided property": {
			f:    "    x Nope\n",
			want: map[diagnostic.Code]int{schema.E_PROPERTY_CONFLICT: 1, schema.E_RELATION_COLLISION: 1, schema.E_UNKNOWN_TYPE: 1},
			at:   []string{"C", "C"},
		},
		"an undecided relation": {
			f:    "    --> R (one) Nope\n",
			want: map[diagnostic.Code]int{schema.E_PROPERTY_CONFLICT: 1, schema.E_RELATION_COLLISION: 1, schema.E_UNKNOWN_TYPE: 1},
			at:   []string{"C", "C"},
		},
		"twins of the definitions that conflict": {
			f:    "    x Integer[0, 5]\n    --> R (one) T\n",
			want: map[diagnostic.Code]int{schema.E_PROPERTY_CONFLICT: 1, schema.E_RELATION_COLLISION: 1},
			at:   []string{"C", "C"},
		},
		"a new rival": {
			f:    "    x Integer[20, 30]\n    --> R (one) V\n",
			want: map[diagnostic.Code]int{schema.E_PROPERTY_CONFLICT: 2, schema.E_RELATION_COLLISION: 3},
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
					if c == schema.E_PROPERTY_CONFLICT || c == schema.E_RELATION_COLLISION {
						at = append(at, typeNamed(issue.Message()))
					}
					if c == schema.E_PROPERTY_CONFLICT && typeNamed(issue.Message()) == "D" {
						a, f := tt.atD[0], tt.atD[1]
						assert.True(t, strings.Contains(issue.Message(), "from "+a+" and "+f) || strings.Contains(issue.Message(), "from "+f+" and "+a),
							"D's conflict %q names %s and %s", issue.Message(), a, f)
					}
				}
				slices.Sort(at)
				assert.Equal(t, tt.at, at)
			})
		}
	}
}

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

const cExtendsMN = "type C extends M, N {\n    id String primary\n}\n"

func TestLoad_ARelationReachedThroughSeveralAncestorsIsOneMember(t *testing.T) {
	t.Parallel()
	s := loadOK(t, "schema \"main\"\n"+target+"abstract type A {\n    --> R (one) T\n    *-> P (one) Q\n}\n"+
		"part type Q {\n    id String primary\n}\nabstract type M extends A {\n}\nabstract type N extends A {\n}\n"+
		cExtendsMN)
	c := schemaType(t, s, "C")
	assert.Len(t, slices.Collect(c.AllAssociations()), 1)
	assert.Len(t, slices.Collect(c.AllCompositions()), 1)
}

// The unknown type is already reported where it is written.
func TestLoad_AMemberOfUnknownTypeDrawsNoInheritanceConflict(t *testing.T) {
	t.Parallel()

	const displaced = "type A {\n    id String primary\n}\ntype A = String\n"
	const lib = "import \"./lib\" as lib\n"
	tests := map[string]struct {
		body string
		want map[diagnostic.Code]int
	}{
		"a displaced name, narrowed by the subtype": {
			body: displaced + "type P {\n    id String primary\n    code A\n}\ntype C extends P {\n    code String[1, 3]\n}\n",
			want: map[diagnostic.Code]int{schema.E_DUPLICATE_TYPE: 1},
		},
		"a displaced name in one of two supertypes": {
			body: displaced + "abstract type M {\n    code A\n}\nabstract type N {\n    code String\n}\ntype C extends M, N {\n    id String primary\n}\n",
			want: map[diagnostic.Code]int{schema.E_DUPLICATE_TYPE: 1},
		},
		"a displaced name in the later of two supertypes": {
			body: displaced + "abstract type M {\n    code A\n}\nabstract type N {\n    code String\n}\ntype C extends N, M {\n    id String primary\n}\n",
			want: map[diagnostic.Code]int{schema.E_DUPLICATE_TYPE: 1},
		},
		"a displaced name as a List element": {
			body: displaced + "type P {\n    id String primary\n    codes List<A>\n}\ntype C extends P {\n    codes List<String>[1, 3]\n}\n",
			want: map[diagnostic.Code]int{schema.E_DUPLICATE_TYPE: 1},
		},
		"a displaced name at an edge property": {
			body: displaced + "type B {\n    id String primary\n}\ntype P {\n    id String primary\n    --> LINK (one) B {\n        w A\n    }\n}\ntype C extends P {\n    --> LINK (one) B {\n        w String\n    }\n}\n",
			want: map[diagnostic.Code]int{schema.E_DUPLICATE_TYPE: 1},
		},
		"a displaced name at an edge property of the subtype": {
			body: displaced + "type B {\n    id String primary\n}\ntype P {\n    id String primary\n    --> LINK (one) B {\n        w String\n    }\n}\ntype C extends P {\n    --> LINK (one) B {\n        w A\n    }\n}\n",
			want: map[diagnostic.Code]int{schema.E_DUPLICATE_TYPE: 1},
		},
		"an unknown name": {
			body: "type P {\n    id String primary\n    code Nope\n}\ntype C extends P {\n    code String[1, 3]\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1},
		},
		"an unknown name in the subtype": {
			body: "type P {\n    id String primary\n    code String\n}\ntype C extends P {\n    code Nope\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1},
		},
		"an unknown name at an edge property": {
			body: "type B {\n    id String primary\n}\ntype P {\n    id String primary\n    --> LINK (one) B {\n        w Nope\n    }\n}\ntype C extends P {\n    --> LINK (one) B {\n        w String\n    }\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1},
		},
		"a datatype whose own definition failed, narrowed by its own kind": {
			body: "type D = List<Nope>\ntype P {\n    id String primary\n    code D\n}\ntype C extends P {\n    code List<String>\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1},
		},
		"a datatype that names itself, narrowed by its own kind": {
			body: "type D = List<D>\ntype P {\n    id String primary\n    code D\n}\ntype C extends P {\n    code List<String>\n}\n",
			want: map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1},
		},
		"a name behind an import that failed": {
			body: lib + "type P {\n    id String primary\n    code lib.Code\n}\ntype C extends P {\n    code String[1, 3]\n}\n",
			want: map[diagnostic.Code]int{schema.E_SYNTAX: 1, schema.E_UPSTREAM_FAIL: 1},
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := loadSourcesErr(t, map[string][]byte{
				"main.yammm": []byte("schema \"main\"\n" + tc.body),
				"lib.yammm":  []byte("schema \"lib\"\ntype Code = Nope\n"),
			})
			wantCounts(t, res, tc.want)
		})
	}
}

const typesBB2 = "type B {\n    id String primary\n}\ntype B2 {\n    id String primary\n}\n"

// An issue that no resolution of an unknown type could clear is still reported beside it.
func TestLoad_AnIssueNoResolutionCouldClearIsReported(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		body string
		want map[diagnostic.Code]int
	}{
		"a property the subtype widens": {
			body: "type P {\n    id String primary\n    code String[1, 3]\n}\ntype C extends P {\n    code Integer\n}\n",
			want: map[diagnostic.Code]int{schema.E_PROPERTY_CONFLICT: 1},
		},
		"a type the parser reports and still builds": {
			body: "type P {\n    id String primary\n    code String[5, 1]\n}\ntype C extends P {\n    code String[1, 3]\n}\n",
			want: map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a property beside one that is not judged": {
			body: "abstract type M {\n    code Nope\n    size String\n}\nabstract type N {\n    code String\n    size Integer\n}\n" +
				cExtendsMN,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a relation beside one that is not judged": {
			body: typesBB2 +
				"abstract type M {\n    --> LINK (one) Nope\n    --> OTHER (one) B\n}\n" +
				"abstract type N {\n    --> LINK (one) B\n    --> OTHER (one) B2\n}\n" +
				cExtendsMN,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_RELATION_COLLISION: 1},
		},
		"a supertype's own shadow warning beside a definition of unknown type": {
			body: "abstract type Base {\n    code String @index\n}\nabstract type P extends Base {\n    code String[1, 3]\n}\n" +
				"abstract type Q {\n    code Nope\n}\ntype C extends P, Q {\n    id String primary\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.W_ANNOTATION_SHADOWED: 1},
		},
		"a datatype whose own definition failed, against another kind": {
			body: "type D = List<Nope>\ntype P {\n    id String primary\n    code D\n}\ntype C extends P {\n    code String\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a datatype that names itself, against another kind": {
			body: "type D = List<D>\ntype P {\n    id String primary\n    code D\n}\ntype C extends P {\n    code String\n}\n",
			want: map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"an edge property the subtype retypes": {
			body: "type B {\n    id String primary\n}\ntype P {\n    id String primary\n    --> LINK (one) B {\n        w Integer\n    }\n}\ntype C extends P {\n    --> LINK (one) B {\n        w String\n    }\n}\n",
			want: map[diagnostic.Code]int{schema.E_RELATION_COLLISION: 1},
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte("schema \"main\"\n" + tc.body)})
			wantCounts(t, res, tc.want)
		})
	}
}

// Two known definitions that differ draw one conflict. A relation whose edge properties differ from both in a
// part that every resolution leaves apart draws its own.
func TestLoad_AKnownPairBesideADefinitionOfUnknownTypeIsJudgedInAnyOrder(t *testing.T) {
	t.Parallel()
	const mLinkDecl = "abstract type M {\n    --> LINK (one) B {\n        w Nope\n    }\n}\n"
	const nODecl = "abstract type N {\n    --> LINK (one) B\n}\nabstract type O {\n    --> LINK (one) B2\n}\n"

	const targets = typesBB2
	tests := map[string]struct {
		supertypes string
		code       diagnostic.Code
		n          int
	}{
		"a property": {"abstract type M {\n    code Nope\n}\nabstract type N {\n    code String\n}\n" +
			"abstract type O {\n    code Integer\n}\n", schema.E_PROPERTY_CONFLICT, 1},
		"an edge property": {targets + mLinkDecl +
			"abstract type N {\n    --> LINK (one) B {\n        w String\n    }\n}\n" +
			"abstract type O {\n    --> LINK (one) B {\n        w Integer\n    }\n}\n", schema.E_RELATION_COLLISION, 1},
		"an edge property beside two relations that differ in target": {targets +
			mLinkDecl +
			nODecl, schema.E_RELATION_COLLISION, 2},
		"a relation target": {targets + "abstract type M {\n    --> LINK (one) Nope\n}\n" +
			nODecl, schema.E_RELATION_COLLISION, 1},
	}
	for name, tc := range tests {
		for _, names := range permutations([]string{"M", "N", "O"}) {
			order := strings.Join(names, ", ")
			t.Run(name+"/"+order, func(t *testing.T) {
				t.Parallel()
				res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte(
					"schema \"main\"\n" + tc.supertypes + "type C extends " + order + " {\n    id String primary\n}\n")})
				wantCounts(t, res, map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, tc.code: tc.n})
			})
		}
	}
}

// A type that re-declares the member with an unknown type withholds only its own verdicts, and a subtype that
// does not judges the pair it inherits.
func TestLoad_AKnownPairIsJudgedBesideADefinitionOfUnknownType(t *testing.T) {
	t.Parallel()

	const supertypes = "abstract type N {\n    code String\n}\nabstract type O {\n    code Integer\n}\n"
	tests := map[string]struct {
		body string
		code diagnostic.Code
	}{
		"the declaration of a type between": {supertypes +
			"type C extends N, O {\n    id String primary\n    code Nope\n}\ntype G extends C {\n}\n", schema.E_PROPERTY_CONFLICT},
		"a supertype's supertype": {"abstract type M {\n    code Nope\n}\n" + supertypes +
			"abstract type K extends N, M {\n}\ntype G extends K, O {\n    id String primary\n}\n", schema.E_PROPERTY_CONFLICT},
		"another edge property of the relation": {"type B {\n    id String primary\n}\n" +
			"type P {\n    id String primary\n    --> LINK (one) B {\n        a Nope\n        b String\n    }\n}\n" +
			"type C extends P {\n    --> LINK (one) B {\n        a String\n        b Integer\n    }\n}\n", schema.E_RELATION_COLLISION},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte("schema \"main\"\n" + tc.body)})
			wantCounts(t, res, map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, tc.code: 1})
		})
	}
}

const cExtendsBaseCode = "type C extends Base {\n    code Nope\n}\n"

// Only the conflict is withheld, so the redeclaration decides nothing about annotations, as one that draws
// the conflict decides nothing.
func TestLoad_ARedeclarationRefusedUnreportedDecidesNoAnnotation(t *testing.T) {
	t.Parallel()
	const lDecl = "abstract type L extends Base {\n}\n"

	const base = "abstract type Base {\n    id String primary\n    code String @index\n}\n"
	tests := map[string]string{
		"the redeclaration is of unknown type": base + cExtendsBaseCode,
		"the inherited definition is of unknown type": "abstract type Base {\n    id String primary\n" +
			"    code Nope @index\n}\ntype C extends Base {\n    code String\n}\n",
		"a subtype beside a supertype that keeps the annotation": base + lDecl +
			"abstract type R extends Base {\n    code Nope\n}\ntype D extends L, R {\n}\n",
		"a subtype, the supertypes in the other order": base + lDecl +
			"abstract type R extends Base {\n    code Nope\n}\ntype D extends R, L {\n}\n",
		"a full-text annotation": "abstract type Base {\n    id String primary\n    code String @fulltext\n}\n" +
			cExtendsBaseCode,
	}
	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte("schema \"main\"\n" + body)})
			wantCounts(t, res, map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1})
		})
	}
}

// The redeclaration reads the same unresolved name as the definition it inherits, so the two agree.
func TestLoad_ARedeclarationOfOneUnknownTypeKeepsItsAnnotationIssues(t *testing.T) {
	t.Parallel()
	const baseDecl = "abstract type Base {\n    id String primary\n    code Nope @index\n}\n"

	tests := map[string]struct {
		body string
		want map[diagnostic.Code]int
	}{
		"the shadow warning": {
			body: baseDecl +
				cExtendsBaseCode,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 2, schema.W_ANNOTATION_SHADOWED: 1},
		},
		"no shadow warning over another unknown type": {
			body: baseDecl +
				"type C extends Base {\n    code Nada\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 2},
		},
		"the disagreement on a subtype": {
			body: "abstract type Base {\n    code Nope @writeOnce\n}\nabstract type L extends Base {\n}\n" +
				"abstract type R extends Base {\n    code Nope\n}\npart type D extends L, R {\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 2, schema.W_ANNOTATION_SHADOWED: 1, schema.E_INVALID_ANNOTATION: 1},
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte("schema \"main\"\n" + tc.body)})
			wantCounts(t, res, tc.want)
		})
	}
}

// A local type and an imported one of the same name must read as two types.
func TestInheritance_IssuesNameEachDeclaringTypeAsTheSchemaReadsIt(t *testing.T) {
	t.Parallel()
	const yBaseDecl = `type Y { id String primary }
abstract type Base { --> R (_:many) Y }`
	cases := []struct {
		name string
		main string
		lib  string
		code diagnostic.Code
		want string
	}{
		{
			name: "a property both declare",
			main: `abstract type Base { p Integer }
type T extends Base, lib.Base { id String primary }`,
			lib:  `abstract type Base { p String }`,
			code: schema.E_PROPERTY_CONFLICT,
			want: `from Base and lib.Base`,
		},
		{
			name: "a property the inheriting type cannot narrow",
			main: `type T extends lib.Base {
	id String primary
	p Integer
}`,
			lib:  `abstract type Base { p String }`,
			code: schema.E_PROPERTY_CONFLICT,
			want: `does not narrow its definition from lib.Base`,
		},
		{
			name: "a property the inheriting type narrows from neither side",
			main: `abstract type Base { x Integer[99999999999999999999, 5] }
type T extends Base, lib.Base {
	id String primary
	x Nope
}`,
			lib:  `abstract type Base { x String }`,
			code: schema.E_PROPERTY_CONFLICT,
			want: `cannot narrow both its definitions from Base and lib.Base`,
		},
		{
			name: "a property both declare, the imported one first",
			main: `abstract type Base { p Integer }
type T extends lib.Base, Base { id String primary }`,
			lib:  `abstract type Base { p String }`,
			code: schema.E_PROPERTY_CONFLICT,
			want: `from lib.Base and Base`,
		},
		{
			name: "a relation both declare",
			main: `type X { id String primary }
abstract type Base { --> R (_:many) X }
type T extends Base, lib.Base { id String primary }`,
			lib:  yBaseDecl,
			code: schema.E_RELATION_COLLISION,
			want: `from Base and lib.Base`,
		},
		{
			name: "a relation both declare, the imported one first",
			main: `type X { id String primary }
abstract type Base { --> R (_:many) X }
type T extends lib.Base, Base { id String primary }`,
			lib:  yBaseDecl,
			code: schema.E_RELATION_COLLISION,
			want: `from lib.Base and Base`,
		},
		{
			name: "an association a part type inherits",
			main: `type Holder {
	id String primary
	*-> PARTS (_:many) P
}
part type P extends lib.Base { name String primary }`,
			lib:  yBaseDecl,
			code: schema.E_INVALID_ASSOCIATION_TARGET,
			want: `inherits association "R" from lib.Base`,
		},
		{
			name: "an annotation a redeclaration drops",
			main: `type T extends lib.Base {
	id String primary
	p String
}`,
			lib:  `abstract type Base { p String @index }`,
			code: schema.W_ANNOTATION_SHADOWED,
			want: `inherited from lib.Base`,
		},
		{
			name: "an annotation two supertypes declare apart",
			main: `abstract type Base { v Vector[3] @vector(cosine) }
type T extends Base, lib.Base { id String primary }`,
			lib:  `abstract type Base { v Vector[3] @vector(euclidean) }`,
			code: schema.E_INVALID_ANNOTATION,
			want: `from Base and lib.Base`,
		},
		{
			name: "an annotation one supertype keeps and another drops",
			main: `abstract type Base { p String @index }
type T extends Base, lib.Mid { id String primary }`,
			lib: `abstract type Base { p String @index }
abstract type Mid extends Base { p String }`,
			code: schema.E_INVALID_ANNOTATION,
			want: `from Base, but lib.Mid drops it`,
		},
		{
			name: "an annotation two supertypes declare apart, the imported one first",
			main: `abstract type Base { v Vector[3] @vector(cosine) }
type T extends lib.Base, Base { id String primary }`,
			lib:  `abstract type Base { v Vector[3] @vector(euclidean) }`,
			code: schema.E_INVALID_ANNOTATION,
			want: `from lib.Base and Base`,
		},
		{
			name: "an annotation an imported supertype keeps and a local one drops",
			main: `abstract type Base { p String @index }
abstract type Mid extends Base { p String }
type T extends lib.Base, Mid { id String primary }`,
			lib:  `abstract type Base { p String @index }`,
			code: schema.E_INVALID_ANNOTATION,
			want: `from lib.Base, but Mid drops it`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, res := loadWithLib(t, "import \"./lib.yammm\" as lib\n"+tc.main, tc.lib)
			var messages []string
			for issue := range res.Issues() {
				if issue.Code() == tc.code {
					messages = append(messages, issue.Message())
				}
			}
			require.Len(t, messages, 1, "%s: %v", tc.code, res)
			assert.Contains(t, messages[0], tc.want)
		})
	}
}

func TestAnnotation_AnIdenticalRedeclarationDropsTheInheritedAnnotation(t *testing.T) {
	t.Parallel()
	s, res := loadNoErr(t, `schema "main"
type Base {
	id String primary
	first_seen Timestamp @writeOnce
}
type Derived extends Base {
	first_seen Timestamp
}`)
	assert.Empty(t, propAnnNames(typeProperty(t, schemaType(t, s, "Derived"), "first_seen")))
	assert.Equal(t, map[diagnostic.Code]int{schema.W_ANNOTATION_SHADOWED: 1}, codeCounts(res))
}

func TestAnnotation_ANarrowingRedeclarationWarnsAtBothDeclarations(t *testing.T) {
	t.Parallel()
	_, res := loadNoErr(t, `schema "main"
type Base {
	id String primary
	state String @index
}
type Derived extends Base {
	state String required
}`)
	assert.Equal(t, []string{
		`W_ANNOTATION_SHADOWED@7:2 re-declaration of property "state" drops annotation(s) @index inherited from Base; re-state them on this declaration to keep them; inherited annotation declared here@4:15`,
	}, issueLines(res))
}

func TestAnnotation_ARestatedAnnotationIsKeptSilently(t *testing.T) {
	t.Parallel()
	s, res := loadNoErr(t, `schema "main"
type Base {
	id String primary
	first_seen Timestamp @writeOnce
}
type Derived extends Base {
	first_seen Timestamp @writeOnce
}`)
	assert.Equal(t, []string{"writeOnce"}, propAnnNames(typeProperty(t, schemaType(t, s, "Derived"), "first_seen")))
	assert.Empty(t, codeCounts(res))
}

func TestAnnotation_EachShadowedDeclarationIsOneWarning(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		body string
		want int
	}{
		"two ancestors' different annotations": {`abstract type A {
	id String primary
	x String @index
}
abstract type B {
	x String @writeOnce
}
type C extends A, B {
	x String
}`, 2},
		"a grandchild that shadows again": {`abstract type Base {
	first_seen Timestamp @writeOnce
}
type Mid extends Base {
	id String primary
	first_seen Timestamp
}
type Leaf extends Mid {
	first_seen Timestamp
}`, 1},
		"a declaration reached through a chain": {`type Base {
	id String primary
	first_seen Timestamp @writeOnce
}
type Mid extends Base {
	m String
}
type Leaf extends Mid {
	first_seen Timestamp
}`, 1},
		"a declaration reached through both arms of a diamond": {`abstract type A {
	id String primary
	x String @index
}
abstract type B extends A {
	b String
}
abstract type C extends A {
	c String
}
type D extends B, C {
	x String
}`, 1},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, res := loadNoErr(t, "schema \"main\"\n"+tt.body)
			assert.Equal(t, map[diagnostic.Code]int{schema.W_ANNOTATION_SHADOWED: tt.want}, codeCounts(res))
		})
	}
}

// Two supertypes can bring one annotation name, so each warning names its supertype.
func TestAnnotation_EachSupertypeThatBringsADroppedAnnotationIsNamed(t *testing.T) {
	t.Parallel()
	_, res := loadNoErr(t, `schema "main"
abstract type A {
	id String primary
	x String @index
}
abstract type B {
	x String @index
}
type C extends A, B {
	x String
}`)
	assert.Equal(t, []string{
		`W_ANNOTATION_SHADOWED@10:2 re-declaration of property "x" drops annotation(s) @index inherited from A; re-state them on this declaration to keep them; inherited annotation declared here@4:11`,
		`W_ANNOTATION_SHADOWED@10:2 re-declaration of property "x" drops annotation(s) @index inherited from B; re-state them on this declaration to keep them; inherited annotation declared here@7:11`,
	}, issueLines(res))
}

func TestAnnotation_AnAncestorWithoutTheAnnotationDoesNotVetoIt(t *testing.T) {
	t.Parallel()
	for _, order := range []string{"Base, Audited", "Audited, Base"} {
		s, res := loadNoErr(t, `schema "main"
abstract type Base {
	id String primary
	created Timestamp
}
abstract type Audited {
	created Timestamp @writeOnce
}
type Entity extends `+order+` {
	name String
}`)
		assert.Equal(t, []string{"writeOnce"}, propAnnNames(typeProperty(t, schemaType(t, s, "Entity"), "created")), "extends %s", order)
		assert.Empty(t, codeCounts(res), "extends %s", order)
	}
}

// The merged property is the narrowest definition, whichever ancestor declares it.
func TestAnnotation_AMergedPropertyHoldsEachAncestorsAnnotations(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		a, b     string
		required bool
	}{
		"two definitions of one shape":    {"x String @index", "x String @writeOnce", false},
		"the earlier definition narrower": {"x String required @index", "x String @writeOnce", true},
		"the later definition narrower":   {"x String @index", "x String required @writeOnce", true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := loadOK(t, "schema \"main\"\nabstract type A {\n\tid String primary\n\t"+tt.a+"\n}\nabstract type B {\n\t"+tt.b+
				"\n}\ntype C extends A, B {\n\textra String\n}\n")
			x := typeProperty(t, schemaType(t, s, "C"), "x")
			assert.Equal(t, []string{"index", "writeOnce"}, propAnnNames(x), "the extends clause's order")
			assert.Equal(t, tt.required, x.IsRequired())
		})
	}
}

// A merged property is a synthesized copy, and the generators key their datatype tables by the declared one.
func TestAnnotation_AMergedPropertysOriginIsTheDeclaredProperty(t *testing.T) {
	t.Parallel()
	s := loadOK(t, `schema "main"
abstract type A {
	id String primary
	created Timestamp
}
abstract type Audited {
	created Timestamp @writeOnce
}
type Entity extends A, Audited {
	name String
}`)
	declared := typeProperty(t, schemaType(t, s, "A"), "created")
	merged := typeProperty(t, schemaType(t, s, "Entity"), "created")
	assert.True(t, merged != declared && merged.Origin() == declared && declared.Origin() == declared,
		"a merged property is a copy whose origin is the declared property, which is its own origin")
	assert.Equal(t, declared.Name(), merged.Name())
	assert.Equal(t, declared.Span(), merged.Span())
	assert.Equal(t, declared.DeclaringScope().String(), merged.DeclaringScope().String())
}

func TestAnnotation_AncestorsThatDisagreeOnAVectorSimilarityConflict(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "main"
abstract type A {
	id String primary
	emb Vector[8] @vector(cosine)
}
abstract type B {
	emb Vector[8] @vector(euclidean)
}
type C extends A, B {
	extra String
}`)
	assert.Equal(t, []string{
		`E_INVALID_ANNOTATION@9:1 type "C" inherits conflicting @vector annotations for property "emb" from A and B; annotation declared here@7:16; conflicting annotation declared here@4:16`,
	}, issueLines(res))
}

func TestAnnotation_AVectorConflictReachedThroughChainsIsOne(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "main"
abstract type G1 {
	emb Vector[8] @vector(cosine)
}
abstract type G2 {
	emb Vector[8] @vector(euclidean)
}
abstract type A extends G1 {}
abstract type B extends G2 {}
type C extends A, B {
	id String primary
}`)
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION: 1})
}

// Comparing an annotation with its own duplicate would add a self-contradictory conflict on every subtype.
func TestAnnotation_ADuplicateOnAnAncestorIsOneIssue(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "main"
abstract type Base {
	id String primary
	emb Vector[8] @vector(cosine) @vector(euclidean)
}
type Derived extends Base {
	x String
}`)
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION: 1})
}

func TestAnnotation_AVectorConflictNamesTheSupertypesThatBringIt(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "main"
abstract type Base { emb Vector[8] }
abstract type Cos { emb Vector[8] @vector(cosine) }
abstract type Euc { emb Vector[8] @vector(euclidean) }
abstract type X extends Base, Cos { xx String }
abstract type M extends Base, Euc { mm String }
type C extends X, M { id String primary }`)
	assert.Equal(t, []string{
		`E_INVALID_ANNOTATION@7:1 type "C" inherits conflicting @vector annotations for property "emb" from X and M; annotation declared here@4:35; conflicting annotation declared here@3:35`,
	}, issueLines(res))
}

func TestAnnotation_APropertyAnnotationIsInherited(t *testing.T) {
	t.Parallel()
	s := loadOK(t, `schema "main"
type Base {
	id String primary
	state String @index
}
type Derived extends Base {
	extra String
}`)
	assert.Equal(t, []string{"index"}, propAnnNames(typeProperty(t, schemaType(t, s, "Derived"), "state")))
}

func TestAnnotation_ATypeAnnotationIsInherited(t *testing.T) {
	t.Parallel()
	s := loadOK(t, `schema "main"
abstract type Base {
	id String primary
	state String
	published_on Date
	@@index(state, published_on)
}
type Derived extends Base {
	extra String
}`)
	assert.Equal(t, []string{"index"}, typeAnnNames(schemaType(t, s, "Derived")))
}

func TestAnnotation_AnInheritedTypeAnnotationEqualToAnOwnOneIsOne(t *testing.T) {
	t.Parallel()
	s := loadOK(t, `schema "main"
abstract type Base {
	id String primary
	state String
	@@index(state)
}
type Derived extends Base {
	@@index(state)
}`)
	assert.Equal(t, []string{"index"}, typeAnnNames(schemaType(t, s, "Derived")))
}

func TestAnnotation_TypeAnnotationsWithOtherArgumentsAreTwo(t *testing.T) {
	t.Parallel()
	s := loadOK(t, `schema "main"
abstract type Base {
	id String primary
	state String
	region String
	@@index(state)
}
type Derived extends Base {
	@@index(region)
}`)
	anns := slices.Collect(schemaType(t, s, "Derived").AllAnnotations())
	require.Len(t, anns, 2)
	assert.Equal(t, []string{"region"}, argTexts(anns[0]), "the own annotation")
	assert.Equal(t, []string{"state"}, argTexts(anns[1]), "the inherited annotation")
}

// The linearized ancestor list holds a parent's ancestors before the parent, so a grandchild sees the
// grandparent's declaration as well as the parent's redeclaration.
func TestAnnotation_ASubtypeInheritsItsParentsDecision(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		base, mid string
		want      []string
	}{
		"a dropped annotation":                 {"x Timestamp required @writeOnce", "x Timestamp required", nil},
		"an annotation dropped by a narrowing": {"x String @index", "x String required", nil},
		"a replaced annotation":                {"x String @index", "x String @writeOnce", []string{"writeOnce"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, res := loadNoErr(t, "schema \"main\"\nabstract type Base {\n\t"+tt.base+"\n}\ntype Mid extends Base {\n\tid String primary\n\t"+
				tt.mid+"\n}\ntype Leaf extends Mid {\n\textra String\n}\n")
			for _, typ := range []string{"Mid", "Leaf"} {
				assert.Equal(t, tt.want, propAnnNames(typeProperty(t, schemaType(t, s, typ), "x")), typ)
			}
			assert.Equal(t, map[diagnostic.Code]int{schema.W_ANNOTATION_SHADOWED: 1}, codeCounts(res))
		})
	}
}

func TestAnnotation_AShadowedChainStillMergesWithAMixin(t *testing.T) {
	t.Parallel()
	for _, order := range []string{"Mid, Mixin", "Mixin, Mid"} {
		s, _ := loadNoErr(t, `schema "main"
abstract type Base {
	state String @writeOnce
}
abstract type Mid extends Base {
	state String
}
abstract type Mixin {
	state String @index
}
type Leaf extends `+order+` {
	id String primary
}`)
		assert.Equal(t, []string{"index"}, propAnnNames(typeProperty(t, schemaType(t, s, "Leaf"), "state")), "extends %s", order)
	}
}

// A supertype from another schema has a TypeID that another completer made.
func TestAnnotation_AnImportedSupertypesAnnotationIsInherited(t *testing.T) {
	t.Parallel()
	s, res := loadWithLib(t, `import "./lib.yammm" as lib
type Doc extends lib.Tracked {
	id String primary
}`, `abstract type Tracked {
	first_seen Timestamp @writeOnce
}`)
	require.NoError(t, diagnostictest.Err(res))
	assert.Equal(t, []string{"writeOnce"}, propAnnNames(typeProperty(t, schemaType(t, s, "Doc"), "first_seen")))
}

func TestAnnotation_AShadowingHoldsAcrossAnImport(t *testing.T) {
	t.Parallel()
	s, res := loadWithLib(t, `import "./lib.yammm" as lib
type Doc extends lib.Shadowed {
	id String primary
}`, `abstract type Tracked {
	first_seen Timestamp @writeOnce
}
abstract type Shadowed extends Tracked {
	first_seen Timestamp
}`)
	require.NoError(t, diagnostictest.Err(res))
	assert.Empty(t, propAnnNames(typeProperty(t, schemaType(t, s, "Doc"), "first_seen")))
}

func TestAnnotation_AnImportedSupertypeMergesWithALocalMixin(t *testing.T) {
	t.Parallel()
	s, res := loadWithLib(t, `import "./lib.yammm" as lib
abstract type Searchable {
	state String @index
}
type Doc extends lib.Audited, Searchable {
	id String primary
}`, `abstract type Audited {
	state String @writeOnce
}`)
	require.NoError(t, diagnostictest.Err(res))
	assert.Equal(t, []string{"writeOnce", "index"}, propAnnNames(typeProperty(t, schemaType(t, s, "Doc"), "state")), "the extends clause's order")
}

// Restating an annotation the load rejects would only draw a second copy of the same error.
func TestAnnotation_ARejectedAnnotationIsNotShadowed(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		decl, redecl string
		want         diagnostic.Code
	}{
		"an unknown annotation":    {"x String @nope", "x String", schema.E_UNKNOWN_ANNOTATION},
		"an ineligible annotation": {"v Vector[4] @index", "v Vector[4]", schema.E_INVALID_ANNOTATION_TARGET},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := loadErr(t, "schema \"main\"\ntype Base {\n\tid String primary\n\t"+tt.decl+"\n}\ntype Derived extends Base {\n\t"+tt.redecl+"\n}\n")
			wantCounts(t, res, map[diagnostic.Code]int{tt.want: 1})
		})
	}
}

func TestInheritance_APropertyConflictReachedThroughChainsIsOne(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "main"
abstract type G1 { x String }
abstract type G2 { x Integer }
abstract type A extends G1 { aa String }
abstract type B extends G2 { bb String }
type C extends A, B { id String primary }`)
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_PROPERTY_CONFLICT: 1})
}

// Editor navigation reads the annotation objects, so they must come from the ancestor that decides the view.
func TestAnnotation_AMergedViewCarriesTheDecidingAncestorsAnnotation(t *testing.T) {
	t.Parallel()
	s, _ := loadNoErr(t, `schema "main"
abstract type A {
	id String primary
	x String @index
}
abstract type B extends A {
	x String @index
}
type D extends B {
	extra String
}`)
	bAnn, ok := typeProperty(t, schemaType(t, s, "B"), "x").Annotation("index")
	require.True(t, ok)
	dAnn, ok := typeProperty(t, schemaType(t, s, "D"), "x").Annotation("index")
	require.True(t, ok)
	assert.Equal(t, bAnn.Span(), dAnn.Span())
}

// Honouring either arm would silently override the other's decision.
func TestAnnotation_ADiamondsArmsThatDisagreeAreAnError(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "main"
abstract type Base { first_seen Timestamp @writeOnce }
abstract type Mutable extends Base { first_seen Timestamp }
abstract type Other extends Base { tag String }
type Doc extends Mutable, Other { id String primary }`)
	assert.Equal(t, []string{
		`W_ANNOTATION_SHADOWED@3:38 re-declaration of property "first_seen" drops annotation(s) @writeOnce inherited from Base; re-state them on this declaration to keep them; inherited annotation declared here@2:43`,
		`E_INVALID_ANNOTATION@5:1 type "Doc" inherits @writeOnce for property "first_seen" from Other, but Mutable drops it; re-state or omit it on Doc to decide; annotation declared here@2:43; dropped by this type's re-declaration@3:1`,
	}, issueLines(res))
}

func TestAnnotation_ADisagreementReachesThroughAChain(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "main"
abstract type Base { first_seen Timestamp @writeOnce }
abstract type Mutable extends Base { first_seen Timestamp }
abstract type Deeper extends Mutable { extra String }
abstract type Other extends Base { tag String }
type Doc extends Deeper, Other { id String primary }`)
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION: 1, schema.W_ANNOTATION_SHADOWED: 1})
}

// A redeclaration that settles a disagreement draws no shadow warning: it is the fix the error asks for.
func TestAnnotation_ADiamondIsSettledBelowOrByBothArms(t *testing.T) {
	t.Parallel()
	const head = "schema \"main\"\nabstract type Base { first_seen Timestamp @writeOnce }\nabstract type Mutable extends Base { first_seen Timestamp }\n"
	tests := map[string]struct {
		body  string
		want  []string
		lines []string
	}{
		"restated below": {
			"abstract type Other extends Base { tag String }\ntype Doc extends Mutable, Other {\n\tid String primary\n\tfirst_seen Timestamp @writeOnce\n}\n",
			[]string{"writeOnce"},
			[]string{
				`W_ANNOTATION_SHADOWED@3:38 re-declaration of property "first_seen" drops annotation(s) @writeOnce inherited from Base; re-state them on this declaration to keep them; inherited annotation declared here@2:43`,
			},
		},
		"omitted below": {
			"abstract type Other extends Base { tag String }\ntype Doc extends Mutable, Other {\n\tid String primary\n\tfirst_seen Timestamp\n}\n",
			nil,
			[]string{
				`W_ANNOTATION_SHADOWED@3:38 re-declaration of property "first_seen" drops annotation(s) @writeOnce inherited from Base; re-state them on this declaration to keep them; inherited annotation declared here@2:43`,
			},
		},
		"dropped by both arms": {
			"abstract type Other extends Base { first_seen Timestamp }\ntype Doc extends Mutable, Other { id String primary }\n",
			nil,
			[]string{
				`W_ANNOTATION_SHADOWED@3:38 re-declaration of property "first_seen" drops annotation(s) @writeOnce inherited from Base; re-state them on this declaration to keep them; inherited annotation declared here@2:43`,
				`W_ANNOTATION_SHADOWED@4:36 re-declaration of property "first_seen" drops annotation(s) @writeOnce inherited from Base; re-state them on this declaration to keep them; inherited annotation declared here@2:43`,
			},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, res := loadNoErr(t, head+tt.body)
			assert.Equal(t, tt.want, propAnnNames(typeProperty(t, schemaType(t, s, "Doc"), "first_seen")))
			assert.Equal(t, tt.lines, issueLines(res))
		})
	}
}

// directSuperTypes reduces the clause to its maximal supertypes, whichever order it is written in.
func TestAnnotation_AnAncestorBesideItsDescendantIsNoDisagreement(t *testing.T) {
	t.Parallel()
	for _, order := range []string{"Drop, Base", "Base, Drop"} {
		_, res := loadNoErr(t, `schema "main"
abstract type Base { x String @writeOnce }
abstract type Drop extends Base { x String }
type Leaf extends `+order+` { id String primary }`)
		assert.Equal(t, map[diagnostic.Code]int{schema.W_ANNOTATION_SHADOWED: 1}, codeCounts(res), "extends %s", order)
	}
}

// An unresolved datatype reference still equals itself.
func TestInheritance_AnUnresolvableDatatypeDoesNotConflictWithItself(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "main"

abstract type A {
	amount ext.Amount
}

abstract type B extends A {
}

abstract type C extends B {
}

type D extends A, B, C {
	id String primary
}
`)
	assert.Equal(t, []string{
		`E_UNKNOWN_TYPE@4:9 unknown type "ext.Amount" in datatype reference: no import declared with alias "ext"`,
	}, issueLines(res))
}

// One edit to the surviving declaration clears both rivals. Naming only the first would send the user to fix
// B and meet C on reload.
func TestInheritance_EqualRelationRivalsAreOneCollisionThatNamesEach(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "main"
type U { id String primary }
type V { id String primary }
abstract type A { --> REL (one) U }
abstract type B { --> REL (one) V }
abstract type C { --> REL (one) V }
type T extends A, B, C { id String primary }`)
	assert.Equal(t, []string{
		`E_RELATION_COLLISION@7:1 type "T" inherits conflicting definitions of relation "REL" from A and B; surviving definition declared here@4:19; conflicting definition declared here@5:19; conflicting definition declared here@6:19`,
	}, issueLines(res))
}

func TestInheritance_DistinctRelationRivalsAreTwoCollisions(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "main"
type U { id String primary }
type V { id String primary }
type W { id String primary }
abstract type A { --> REL (one) U }
abstract type B { --> REL (one) V }
abstract type C { --> REL (one) W }
type T extends A, B, C { id String primary }`)
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_RELATION_COLLISION: 2})
}

// A suppression recorded for a rejected declaration would point the user at the subtype, when the only real
// fix is at the rejected declaration. Mark's definition is a twin of Base's, so the conflict forms at Mid
// alone.
func TestAnnotation_ARejectedRedeclarationSuppressesNothing(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "main"
abstract type Base { x String @index }
abstract type Mark { x String @index }
abstract type Mid extends Base { x Integer }
type Leaf extends Mid, Mark { id String primary }`)
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_PROPERTY_CONFLICT: 1})
}

// A clash between the type's own definition and an inherited one is reported as that declaration, whichever
// definition survives.
func TestInheritance_AnOwnRelationThatClashesIsReportedAsDeclared(t *testing.T) {
	t.Parallel()
	const base = "schema \"s\"\n\ntype Customer {\n    id String primary\n}\n\npart type Line {\n    n String\n}\n\n" +
		"abstract type HasCustomer {\n    id String primary\n    --> CUSTOMER (one) Customer\n    *-> LINES (one) Line\n}\n\n" +
		"type Company {\n    id String primary\n}\n\n"
	tests := map[string]struct {
		body string
		want []string
	}{
		"another target": {
			"type Order extends HasCustomer {\n    --> CUSTOMER (one) Company\n}\n",
			[]string{`E_RELATION_COLLISION@21:1 type "Order" declares relation "CUSTOMER", which conflicts with its definition from HasCustomer; the type's own definition@22:5; conflicting definition declared here@13:5`},
		},
		"another multiplicity of a composition": {
			"type Order extends HasCustomer {\n    *-> LINES (many) Line\n}\n",
			[]string{`E_RELATION_COLLISION@21:1 type "Order" declares relation "LINES", which conflicts with its definition from HasCustomer; the type's own definition@22:5; conflicting definition declared here@14:5`},
		},
		"an unknown target and another multiplicity": {
			"type Order extends HasCustomer {\n    --> CUSTOMER (many) Nope\n}\n",
			[]string{
				`E_RELATION_COLLISION@21:1 type "Order" declares relation "CUSTOMER", which conflicts with its definition from HasCustomer; the type's own definition@22:5; definition declared here@13:5`,
				`E_UNKNOWN_TYPE@22:25 type "Nope" referenced in association "CUSTOMER" does not exist`,
			},
		},
		"two equal inherited definitions": {
			"abstract type Other {\n    --> CUSTOMER (one) Customer\n}\n\ntype Order extends HasCustomer, Other {\n    --> CUSTOMER (one) Company\n}\n",
			[]string{`E_RELATION_COLLISION@25:1 type "Order" declares relation "CUSTOMER", which conflicts with its definition from HasCustomer; the type's own definition@26:5; conflicting definition declared here@13:5; conflicting definition declared here@22:5`},
		},
		"an own definition that joins a clash of two inherited ones": {
			"abstract type Other {\n    --> CUSTOMER (many) Customer\n}\n\ntype Order extends HasCustomer, Other {\n    --> CUSTOMER (many) Nope\n}\n",
			[]string{
				`E_RELATION_COLLISION@25:1 type "Order" inherits conflicting definitions of relation "CUSTOMER" from HasCustomer and Other; definition declared here@13:5; conflicting definition declared here@22:5; conflicting definition declared here@26:5`,
				`E_UNKNOWN_TYPE@26:25 type "Nope" referenced in association "CUSTOMER" does not exist`,
			},
		},
		"two inherited definitions": {
			"abstract type Other {\n    --> CUSTOMER (one:many) Customer\n}\n\ntype Order extends HasCustomer, Other {\n    --> CUSTOMER (many) Customer\n}\n",
			[]string{
				`E_RELATION_COLLISION@25:1 type "Order" declares relation "CUSTOMER", which conflicts with its definition from HasCustomer; the type's own definition@26:5; conflicting definition declared here@13:5`,
				`E_RELATION_COLLISION@25:1 type "Order" declares relation "CUSTOMER", which conflicts with its definition from Other; the type's own definition@26:5; conflicting definition declared here@22:5`,
			},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, issueLines(loadErr(t, base+tt.body)))
		})
	}
}

func TestInheritance_EqualInheritedRelationsAreOne(t *testing.T) {
	t.Parallel()
	s, res := loadNoErr(t, `schema "s"

type Customer {
	id String primary
}

abstract type A {
	id String primary
	--> CUSTOMER (one) Customer
}

abstract type B {
	id String primary
	--> CUSTOMER (one) Customer
}

type Order extends A, B {
	n Integer
}
`)
	assert.Empty(t, codeCounts(res))
	assert.Len(t, slices.Collect(schemaType(t, s, "Order").AllAssociations()), 1)
}

func TestInheritance_ARivalReachedTwiceIsRelatedOnce(t *testing.T) {
	t.Parallel()
	const relTargets = "type A1 {\n\tid String primary\n}\n\ntype B1 {\n\tid String primary\n}\n\n"
	const rivals = relTargets + "abstract type S {\n\t--> FOO (one) A1\n}\n\nabstract type R {\n\t--> FOO (one) B1\n}\n\nabstract type X1 extends R {\n}\n\n"
	tests := map[string]struct {
		src  string
		want []string
	}{
		"a property origin": {
			"schema \"o\"\n\nabstract type S {\n\tname Integer\n}\n\nabstract type R {\n\tname Boolean\n}\n\nabstract type X1 extends R {\n}\n\nabstract type X2 {\n\tname Boolean\n}\n\ntype T extends S, X1, X2 {\n\tid String primary\n}\n",
			[]string{
				`E_PROPERTY_CONFLICT@18:1 type "T" inherits definitions of property "name" from S and R, and neither narrows the other; definition declared here@4:2; definition declared here@8:2; definition declared here@15:2`,
			},
		},
		"a relation rival": {"schema \"r\"\n\n" + rivals + "type T extends S, X1 {\n\tid String primary\n}\n", []string{
			`E_RELATION_COLLISION@22:1 type "T" inherits conflicting definitions of relation "FOO" from S and R; surviving definition declared here@12:2; conflicting definition declared here@16:2`,
		}},
		"two routes": {"schema \"t\"\n\n" + rivals + "abstract type X2 extends R {\n}\n\ntype T extends S, X1, X2 {\n\tid String primary\n}\n", []string{
			`E_RELATION_COLLISION@25:1 type "T" inherits conflicting definitions of relation "FOO" from S and R; surviving definition declared here@12:2; conflicting definition declared here@16:2`,
		}},
		"a merged copy": {
			"schema \"m\"\n\nabstract type Base {\n\tx String @index\n}\n\nabstract type Ann {\n\tx String @fulltext\n}\n\nabstract type P1 extends Base, Ann {\n}\n\nabstract type Wide {\n\tx Integer\n}\n\ntype T extends P1, Wide {\n\tid String primary\n}\n",
			[]string{
				`E_PROPERTY_CONFLICT@18:1 type "T" inherits definitions of property "x" from Base and Wide, and neither narrows the other; definition declared here@4:2; definition declared here@8:2; definition declared here@15:2`,
			},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, issueLines(loadErr(t, tt.src)))
		})
	}
}

func TestInherit_ACycleRelatesEachExtendsReferenceInItsDirection(t *testing.T) {
	t.Parallel()
	res := loadErr(t, "schema \"s\"\ntype A extends B {\n    id String primary\n}\ntype B extends A {\n    k String primary\n}\n")
	assert.Equal(t, []string{
		`E_INHERIT_CYCLE@2:1 inheritance cycle detected: A -> B -> A; A extends B@2:16; B extends A@5:16`,
	}, issueLines(res))
}

// A supertype that the clause names after one of its descendants is listed once, where the linearization first
// reaches it.
func TestInheritance_ASupertypeReachedTwiceIsListedOnce(t *testing.T) {
	t.Parallel()
	s := loadOK(t, "schema \"s\"\nabstract type A {\n    a String\n}\nabstract type B extends A {\n    b String\n}\ntype T extends B, A {\n    id String primary\n}\n")
	assert.Equal(t, []string{"A", "B"}, memberNames(schemaType(t, s, "T").SuperTypes()))
	assert.Equal(t, []string{"B", "T"}, memberNames(schemaType(t, s, "A").SubTypes()))
}

func TestInvariant_APairASupertypeReportedIsNotReportedAgain(t *testing.T) {
	t.Parallel()
	for _, clause := range []string{"A, B, S3", "S3, A, B"} {
		res := loadErr(t, "schema \"s\"\nabstract type M1 {\n    ! \"r\" 1 > 0\n}\nabstract type M2 {\n    ! \"r\" 2 > 0\n}\n"+
			"abstract type S3 extends M1, M2 {\n}\nabstract type A {\n    ! \"r\" 1 > 0\n}\nabstract type B {\n    ! \"r\" 2 > 0\n}\n"+
			"type T extends "+clause+" {\n    id String primary\n}\n")
		assert.Equal(t, []string{
			`E_INVARIANT_CONFLICT@8:1 type "S3" inherits definitions of invariant "r" with different expressions, "1 > 0" and "2 > 0"; expressions are compared structurally; kept definition declared here@3:5; conflicting definition declared here@6:5`,
		}, issueLines(res), "extends %s", clause)
	}
}

func TestAnnotation_OneAnnotationReachedTwiceIsOne(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		body, want string
	}{
		"from two supertypes": {
			"abstract type A {\n    x String @index\n}\nabstract type B {\n    x String @index\n}\ntype C extends A, B {\n    id String primary\n}\n", "index",
		},
		"through both arms of a diamond": {
			"abstract type A {\n    x String @index\n}\nabstract type B extends A {\n    b String\n}\nabstract type D extends A {\n    d String\n}\n" +
				"type C extends B, D {\n    id String primary\n}\n", "index",
		},
		"with equal arguments": {
			"abstract type A {\n    x Vector[8] @vector(cosine)\n}\nabstract type B {\n    x Vector[8] @vector(cosine)\n}\ntype C extends A, B {\n    id String primary\n}\n", "vector",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, res := loadNoErr(t, "schema \"s\"\n"+tt.body)
			assert.Empty(t, codeCounts(res))
			assert.Equal(t, []string{tt.want}, propAnnNames(typeProperty(t, schemaType(t, s, "C"), "x")))
		})
	}
}

func TestAnnotation_ADisagreementIsReportedOncePerTypeAndAnnotation(t *testing.T) {
	t.Parallel()
	res := loadErr(t, "schema \"s\"\nabstract type A {\n    emb Vector[8] @vector(cosine)\n}\nabstract type B {\n    emb Vector[8] @vector(euclidean)\n}\n"+
		"abstract type C {\n    emb Vector[8] @vector(euclidean)\n}\ntype D extends A, B, C {\n    id String primary\n}\n")
	assert.Equal(t, []string{
		`E_INVALID_ANNOTATION@11:1 type "D" inherits conflicting @vector annotations for property "emb" from A and B; annotation declared here@6:19; conflicting annotation declared here@3:19`,
	}, issueLines(res))
}

// A type that omits a contested annotation drops it for its subtypes too, so a later supertype that keeps it
// disagrees.
func TestAnnotation_AnOmissionThatSettlesADisagreementHoldsBelow(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "s"
abstract type Base { first_seen Timestamp @writeOnce }
abstract type Mutable extends Base { first_seen Timestamp }
abstract type Other extends Base { tag String }
abstract type Doc extends Mutable, Other {
    first_seen Timestamp
}
abstract type Keep { first_seen Timestamp @writeOnce }
type Leaf extends Doc, Keep { id String primary }
`)
	assert.Equal(t, []string{
		`W_ANNOTATION_SHADOWED@3:38 re-declaration of property "first_seen" drops annotation(s) @writeOnce inherited from Base; re-state them on this declaration to keep them; inherited annotation declared here@2:43`,
		`E_INVALID_ANNOTATION@9:1 type "Leaf" inherits @writeOnce for property "first_seen" from Keep, but Doc drops it; re-state or omit it on Leaf to decide; annotation declared here@8:43; dropped by this type's re-declaration@5:1`,
	}, issueLines(res))
}

// An edge property of unknown type still differs from another by its List length bounds, whichever comes first.
func TestInheritance_EdgePropertiesOfUnknownTypeCompareTheirBoundsInEveryOrder(t *testing.T) {
	t.Parallel()
	for _, pair := range [][2]string{
		{"w List<Nope>[1, 2]", "w List<Integer>[0, 5]"},
		{"w List<Integer>[0, 5]", "w List<Nope>[1, 2]"},
		{"w List<Nope>[0, 5]", "w List<Integer>[1, 2]"},
		{"w List<Integer>[1, 2]", "w List<Nope>[0, 5]"},
	} {
		res := loadErr(t, "schema \"s\"\ntype Z {\n    id String primary\n}\nabstract type A {\n    --> R (one) Z {\n        "+pair[0]+
			"\n    }\n}\nabstract type B {\n    --> R (one) Z {\n        "+pair[1]+"\n    }\n}\ntype T extends A, B {\n    id String primary\n}\n")
		assert.Equal(t, map[diagnostic.Code]int{schema.E_INVALID_EDGE_PROPERTY_TYPE: 2, schema.E_UNKNOWN_TYPE: 1, schema.E_RELATION_COLLISION: 1}, codeCounts(res), "%s then %s", pair[0], pair[1])
	}
}

// An invariant that reads an association's target key must read the composite key the target declares, and
// draw no issue of its own.
func TestPrimaryKey_AKeyOfUnknownKindStaysInItsTypesKey(t *testing.T) {
	t.Parallel()
	for _, key := range []struct {
		decl string
		want map[diagnostic.Code]int
	}{
		{"Vector[0]", map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_INVALID_PRIMARY_KEY_TYPE: 1}},
		{"Nope", map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1}},
	} {
		res := loadErr(t, `schema "s"
type T {
	id `+key.decl+` primary
	k String primary
}
type U {
	id String primary
	--> REL (one) T
	! "x" REL[0] - 1 > 0
}
`)
		wantCounts(t, res, key.want)
	}
}

func TestPrimaryKey_AKeyOfUnknownKindStillMakesAnIndexOnItRedundant(t *testing.T) {
	t.Parallel()
	res := loadErr(t, "schema \"s\"\nabstract type A {\n    k String primary @index\n}\ntype C extends A {\n    k Nope primary\n}\n")
	assert.Equal(t, []string{
		`E_INVALID_ANNOTATION_TARGET@3:5 @index on primary-key property "k" is redundant: "C" keys on it alone, so the uniqueness constraint it emits already backs an index; primary key emitted here@5:1`,
		`E_UNKNOWN_TYPE@6:7 unknown type "Nope" in datatype reference; a property type must be a built-in or a declared datatype`,
	}, issueLines(res))
}

// The narrowest inherited definition holds the place even when no direct supertype's view is that definition,
// as when the supertype that brings it refused its own redeclaration.
func TestInheritance_TheNarrowestDefinitionHoldsThePlaceBesideARefusedRedeclaration(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "s"
abstract type S1 {
    fooBar Integer
}
abstract type A {
    fooBar Integer[0, 10]
}
abstract type S2 extends A {
    fooBar Integer[0, 100]
}
type T extends S1, S2 {
    id String primary
    foobar String
}
`)
	assert.Equal(t, []string{
		`E_PROPERTY_CONFLICT@8:1 type "S2" declares property "fooBar", which does not narrow its definition from A; the type's own definition@9:5; inherited definition it does not narrow@6:5`,
		`E_CASE_COLLISION@13:5 property "foobar" in type "T" collides with "fooBar" (case-insensitive); collides with this declaration@6:5`,
	}, issueLines(res))
}

// An own definition whose arguments the parser refused can narrow two disjoint definitions, so it draws only
// the parser's issues.
func TestInheritance_AnOwnDefinitionTheParserRefusedConflictsWithNothing(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		a, b, own string
		want      []string
	}{
		"inverted bounds": {"Integer[0, 5]", "Integer[10, 20]", "Integer[10, 0]", []string{
			`E_INVALID_CONSTRAINT@6:7 integer bounds inverted: min 10 > max 0`,
		}},
		"empty values": {`Enum["a", "b"]`, `Enum["c", "d"]`, `Enum["", ""]`, []string{
			`E_INVALID_CONSTRAINT@6:12 enum value cannot be empty`,
			`E_INVALID_CONSTRAINT@6:16 enum value cannot be empty`,
		}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := loadErr(t, "schema \"s\"\nabstract type A { x "+tt.a+" }\nabstract type B { x "+tt.b+" }\ntype T extends A, B {\n    id String primary\n    x "+tt.own+"\n}\n")
			assert.Equal(t, tt.want, issueLines(res))
		})
	}
}

func TestLoad_InheritCycle_ThroughARepeatedSupertypeIsOneIssue(t *testing.T) {
	t.Parallel()
	for _, source := range []string{
		"schema \"m\"\ntype A extends A, A { id String primary }\n",
		"schema \"m\"\ntype A extends B { id String primary }\ntype B extends A, A { id String primary }\n",
		"schema \"m\"\ntype B extends A { id String primary }\ntype A extends B, B { id String primary }\n",
	} {
		wantCounts(t, loadErr(t, source), map[diagnostic.Code]int{schema.E_INHERIT_CYCLE: 1})
	}
}

// Every reader of the clause sees one edge.
func TestLoad_RepeatedSupertypeIsOneEdge(t *testing.T) {
	t.Parallel()
	res := loadErr(t, "schema \"m\"\ntype A extends Nope, Nope { id String primary }\n")
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1})

	s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), "schema \"m\"\ntype B { id String primary }\ntype A extends B, B { }\n", "m.yammm", schema.WithWarnings(warn))
	})
	require.NoError(t, diagnostictest.Err(res))
	a, ok := s.Type("A")
	require.True(t, ok, "no type A")
	assert.Len(t, slices.Collect(a.Inherits()), 1)
}

// The cycle's message and span must not depend on map order.
func TestLoad_InheritCycle_ReportedFromTheFirstDeclaration(t *testing.T) {
	t.Parallel()
	const source = "schema \"m\"\ntype W extends U { id String primary }\ntype U extends W { id String primary }\n"
	for range 64 {
		res := loadErr(t, source)
		wantCounts(t, res, map[diagnostic.Code]int{schema.E_INHERIT_CYCLE: 1})
		for issue := range res.Issues() {
			require.Equal(t, "inheritance cycle detected: W -> U -> W", issue.Message())
			require.Equal(t, 2, issue.Span().Start.Line, "W's declaration")
		}
	}
}

// The key's type is unknowable, not invalid, and the declared primary is not absent.
func TestLoad_FailedImport_AliasTypedPrimaryKeySuppressed(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./ghost" as other
type Thing { id other.IdType primary }`),
	})

	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_IMPORT_RESOLVE:           1,
		schema.E_INVALID_PRIMARY_KEY_TYPE: 0,
		schema.E_NO_PRIMARY_KEY:           0,
	})
}

// An undeclared local name has no import failure to defer to. A suppression keyed on mere unresolvedness
// would turn this failure into a clean load.
func TestLoad_UnknownNamePrimaryKey_StaysRejected(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "main"
type Thing { id Mystery primary }`)

	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_UNKNOWN_TYPE:             1,
		schema.E_INVALID_PRIMARY_KEY_TYPE: 0,
		schema.E_NO_PRIMARY_KEY:           0,
	})
}

// Integer is not a permitted key type, and the type still declares a primary.
func TestLoad_NonKeyablePrimaryKey_NoAbsenceBlame(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "main"
type Thing { id Integer primary }`)

	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_INVALID_PRIMARY_KEY_TYPE: 1,
		schema.E_NO_PRIMARY_KEY:           0,
	})
}

// Every descendant's merged property set carries the same inherited Property.
func TestLoad_InheritedRejectedPrimaryKey_ReportedOnce(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "main"
type Base { id Integer primary }
type C1 extends Base { a String }
type C2 extends Base { b String }`)

	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_INVALID_PRIMARY_KEY_TYPE: 1,
		schema.E_NO_PRIMARY_KEY:           0,
	})
}

func TestLoad_QualifiedPrimaryKeyNamingNoImport_SingleError(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "d"

type Thing {
	id bogus.IdType primary
}
`)
	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_UNKNOWN_TYPE:             1,
		schema.E_INVALID_PRIMARY_KEY_TYPE: 0,
		schema.E_NO_PRIMARY_KEY:           0,
	})
}

// The import resolves but does not declare the datatype, so alias resolution reports it and the primary-key
// check defers.
func TestLoad_PrimaryKeyTypedByResolvedImportMissingDatatype_SingleUnknownType(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./other" as other
type Thing { id other.Missing primary }`),
		"other.yammm": []byte(otherCodeSchema),
	})

	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_UNKNOWN_TYPE:             1,
		schema.E_INVALID_PRIMARY_KEY_TYPE: 0,
		schema.E_NO_PRIMARY_KEY:           0,
	})
}

func TestLoad_PrimaryKeyTypedByResolvedImportedDatatype_Resolves(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./other" as other
type Thing { id other.Code primary }`),
		"other.yammm": []byte(otherCodeSchema),
	}, "main.yammm", schema.WithModuleRoot(t.TempDir()))
	require.NoError(t, err, "a primary key typed by a resolved imported datatype loads cleanly")
	require.False(t, s.IsZero(), "expected a non-zero schema")
}

// The entry imports b, where b.B extends c.C, and never imports c.
func TestLoad_InheritsThroughASchemaItNeverImports(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeHostPathFile(t, filepath.Join(dir, "c.yammm"), "schema \"c\"\n\ntype C {\n\tid String primary\n\textra String\n}\n")
	writeHostPathFile(t, filepath.Join(dir, "b.yammm"), "schema \"b\"\n\nimport \"./c\" as c\n\ntype B extends c.C {\n\tname String\n}\n")
	writeHostPathFile(t, filepath.Join(dir, "x.yammm"), "schema \"x\"\n\nimport \"./b\" as b\n\ntype X extends b.B {\n\tmine String\n}\n")
	x, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), filepath.Join(dir, "x.yammm"), schema.WithModuleRoot(dir), schema.WithWarnings(warn))
	})
	require.False(t, x.IsZero(), "load x: %s", issueLines(res))
	require.NoError(t, diagnostictest.Err(res), "%s", issueLines(res))
	xt, ok := x.Type("X")
	require.True(t, ok, "x declares no type X")
	got := map[string]bool{}
	for p := range xt.AllProperties() {
		got[p.Name()] = true
	}
	for _, want := range []string{"id", "extra", "name", "mine"} {
		assert.True(t, got[want], "X lacks the inherited property %q; it has %v", want, got)
	}
}

// The declarations are in c, which the entry never imports, so the walk reaches b.M's merged copy first and
// Y's annotation copies it again.
func TestLoad_OriginOfACopyOfACopyIsTheDeclaredProperty(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeHostPathFile(t, filepath.Join(dir, "c.yammm"), "schema \"c\"\n\nabstract type N1 {\n\tid String primary\n\tx Timestamp\n}\n\nabstract type N2 {\n\tx Timestamp @writeOnce\n}\n")
	writeHostPathFile(t, filepath.Join(dir, "b.yammm"), "schema \"b\"\n\nimport \"./c\" as c\n\nabstract type M extends c.N1, c.N2 {\n\ty String\n}\n")
	writeHostPathFile(t, filepath.Join(dir, "x.yammm"), "schema \"x\"\n\nimport \"./b\" as b\n\nabstract type Y {\n\tx Timestamp @index\n}\n\ntype T extends b.M, Y {\n\tz String\n}\n")
	x, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), filepath.Join(dir, "x.yammm"), schema.WithModuleRoot(dir), schema.WithWarnings(warn))
	})
	require.False(t, x.IsZero(), "load x: %s", issueLines(res))
	require.NoError(t, diagnostictest.Err(res), "%s", issueLines(res))

	property := func(s schema.Schema, typeName string) schema.Property {
		t.Helper()
		typ, ok := s.Type(typeName)
		require.True(t, ok, "%s declares no type %s", s.Name(), typeName)
		p, ok := typ.Property("x")
		require.True(t, ok, "%s holds no property x", typeName)
		return p
	}
	b := resolveImportSchema(t, x, "b")
	declared := property(resolveImportSchema(t, b, "c"), "N1")
	copied := property(b, "M")
	merged := property(x, "T")
	require.False(t, copied == declared || merged == copied, "each merge carries its own copy, or the fixture holds no copy of a copy")
	assert.True(t, merged.Origin() == declared, "Origin of a copy of a copy is the declared property, not the copy it was merged from") //nolint:testifylint // == on a record handle compares identity; assert.Equal compares content
}

// A primary key is a string, a UUID, a date or a timestamp, or an alias of one.
func TestLoad_APrimaryKeyIsAStringUUIDDateOrTimestamp(t *testing.T) {
	t.Parallel()
	for typ, allowed := range map[string]bool{
		"String": true, "UUID": true, "Date": true, "Timestamp": true, "Key": true,
		"Integer": false, "Float": false, "Boolean": false, `Enum["a", "b"]`: false, `Pattern["x"]`: false,
		"Vector[3]": false, "List<String>": false, "Count": false,
	} {
		t.Run(typ, func(t *testing.T) {
			t.Parallel()
			s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.LoadString(t.Context(), "schema \"s\"\ntype Key = String\ntype Count = Integer\ntype T {\n\tid "+typ+" primary\n}\n", "s.yammm", schema.WithWarnings(warn))
			})
			if allowed {
				assert.False(t, s.IsZero(), "%v", res)
				return
			}
			assert.Equal(t, []string{"E_INVALID_PRIMARY_KEY_TYPE"}, issueCodes(res))
		})
	}
}
