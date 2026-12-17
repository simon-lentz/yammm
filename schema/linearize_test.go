package schema_test

import (
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/diag"
)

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
				want := map[int]int{2: 1, 3: 1, 4: 1}
				if got := relatedLines(res, "C"); !maps.Equal(got, want) {
					t.Errorf("A extends %s, B extends %s, C extends %s: related lines %v; want %v", a, b, c, got, want)
				}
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
	if got, want := relatedLines(res, "T"), map[int]int{2: 1, 4: 1, 5: 1}; !maps.Equal(got, want) {
		t.Errorf("related lines %v; want %v", got, want)
	}
}

func TestInvariant_ARivalOfARefusedLiteralIsNamed(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "s"
abstract type K { ! "m" 1 > 99999999999999999999 }
abstract type A { ! "m" 1 > 1 }
abstract type B { ! "m" 1 > 2 }
abstract type T extends K, A, B { }
`)
	if got, want := relatedLines(res, "T"), map[int]int{2: 1, 4: 1}; !maps.Equal(got, want) {
		t.Errorf("related lines %v; want %v", got, want)
	}
}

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
		if !maps.Equal(first, last) {
			t.Errorf("%s: %v with T declared first, %v with T declared last", name, first, last)
		}
	}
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
