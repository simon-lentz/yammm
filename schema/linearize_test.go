package schema_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/diag"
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
