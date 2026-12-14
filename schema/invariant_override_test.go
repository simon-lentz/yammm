package schema_test

import (
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/schema"
)

// Depth two is the shallowest at which a merge can pick the wrong declaration: at depth one the child's own
// wins by keep-first.
const overrideChain = `schema "x"

abstract type A {
    id String primary
    n Integer
    ! "bound" n > 0
}

type B extends A {
    ! "bound" n > 100
}

type C extends B {
}
`

func loadOverrideChain(t *testing.T) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), overrideChain, "x.yammm")
	if err != nil {
		t.Fatalf("load: %s", err)
	}
	return s
}

func invariantNamed(t *testing.T, typ schema.Type, name string) schema.Invariant {
	t.Helper()
	for inv := range typ.AllInvariants() {
		if inv.Name() == name {
			return inv
		}
	}
	t.Fatalf("type %q carries no invariant %q", typ.Name(), name)
	return schema.Invariant{}
}

// The linearized ancestor list puts the grandparent first, so a merge that walked it would pick the
// grandparent's declaration. Both are named "bound", so the goldens, which record names, cannot see it.
func TestInvariantOverride_SubtypeInheritsTheNearestDeclaration(t *testing.T) {
	s := loadOverrideChain(t)

	typeB, ok := s.Type("B")
	if !ok {
		t.Fatal("type B missing")
	}
	typeC, ok := s.Type("C")
	if !ok {
		t.Fatal("type C missing")
	}

	ownB := slices.Collect(typeB.Invariants())
	if len(ownB) != 1 {
		t.Fatalf("B declares %d invariants, want 1", len(ownB))
	}

	if got := invariantNamed(t, typeC, "bound"); got != ownB[0] {
		t.Errorf("C inherited a different %q declaration than B's own — the grandparent's original reappeared past the parent that replaced it", "bound")
	}
}

func TestInvariantOverride_TheShadowedDeclarationIsNotAlsoInherited(t *testing.T) {
	s := loadOverrideChain(t)

	typeC, ok := s.Type("C")
	if !ok {
		t.Fatal("type C missing")
	}

	count := 0
	for inv := range typeC.AllInvariants() {
		if inv.Name() == "bound" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("C carries %d invariants named %q, want 1", count, "bound")
	}
}

// A property's nearer declaration narrows the farther one, and invariant expressions admit no narrowing
// relation.
func TestInvariantOverride_PropertiesWereAlreadyCorrect(t *testing.T) {
	s, err := schema.LoadString(t.Context(), `schema "x"

abstract type A {
    id String primary
    code String
}

type B extends A {
    code String[1, 3]
}

type C extends B {
}
`, "x.yammm")
	if err != nil {
		t.Fatalf("load: %s", err)
	}

	typeC, ok := s.Type("C")
	if !ok {
		t.Fatal("type C missing")
	}
	prop, ok := typeC.Property("code")
	if !ok {
		t.Fatal("C carries no property \"code\"")
	}
	typeB, ok := s.Type("B")
	if !ok {
		t.Fatal("type B missing")
	}
	ownB, ok := typeB.Property("code")
	if !ok {
		t.Fatal("B carries no property \"code\"")
	}
	if prop.Origin() != ownB.Origin() {
		t.Error("C.code does not originate at B's narrowed declaration")
	}
}
