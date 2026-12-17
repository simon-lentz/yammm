package schema_test

import (
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
)

func loadRules(t *testing.T, src string) diag.Result {
	t.Helper()
	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), src, "s.yammm", schema.WithWarnings(warn))
	})
	return res
}

func countCode(res diag.Result, code diag.Code) int {
	n := 0
	for is := range res.Issues() {
		if is.Code() == code {
			n++
		}
	}
	return n
}

func issueWith(res diag.Result, code diag.Code, fragment string) (diag.Issue, bool) {
	for is := range res.Issues() {
		if is.Code() == code && strings.Contains(is.Message(), fragment) {
			return is, true
		}
	}
	return diag.Issue{}, false
}

// Two same-named targets in different schemas are two definitions, so the relations compare by target
// identity.
func TestRelationCollision_ShadowingRelationWithADifferentTarget(t *testing.T) {
	t.Parallel()

	const src = `schema "s"

type Customer {
    id String primary
}

type Company {
    id String primary
}

abstract type HasCustomer {
    id String primary
    --> CUSTOMER (one) Customer
}

type Order extends HasCustomer {
    --> CUSTOMER (one) Company
}
`
	res := loadRules(t, src)
	if _, ok := issueWith(res, diag.E_RELATION_COLLISION, `"CUSTOMER"`); !ok {
		t.Errorf("an own relation replacing an inherited one bound to a different type must collide; got %v", res)
	}
}

func TestRelationCollision_IdenticalInheritedDefinitionsMerge(t *testing.T) {
	t.Parallel()

	const src = `schema "s"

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
`
	if res := loadRules(t, src); diagtest.Err(res) != nil {
		t.Errorf("identical inherited relations must merge silently: %v", res)
	}
}

func TestPartType_CannotInheritAnAssociation(t *testing.T) {
	t.Parallel()

	const src = `schema "s"

type Customer {
    id String primary
}

abstract type HasOwner {
    id String primary
    --> OWNER (one) Customer
}

part type Line extends HasOwner {
    qty Integer
}

type Order {
    id String primary
    *-> LINES (one:many) Line
}
`
	res := loadRules(t, src)
	is, ok := issueWith(res, diag.E_INVALID_ASSOCIATION_TARGET, `"Line"`)
	if !ok {
		t.Fatalf("a part type inheriting an association must be refused; got %v", res)
	}
	if !strings.Contains(is.Message(), "inherits") {
		t.Errorf("the diagnostic should say the association is inherited: %q", is.Message())
	}
}

func TestPartType_InheritedAssociationReportedOnce(t *testing.T) {
	t.Parallel()

	const src = `schema "s"

type Customer {
    id String primary
}

abstract type HasOwner {
    id String primary
    --> OWNER (one) Customer
}

part type Line extends HasOwner {
    qty Integer
}

part type SpecialLine extends Line {
    note String
}

type Order {
    id String primary
    *-> LINES (one:many) Line
    *-> SPECIALS (one:many) SpecialLine
}
`
	res := loadRules(t, src)
	if n := countCode(res, diag.E_INVALID_ASSOCIATION_TARGET); n != 1 {
		t.Fatalf("want one E_INVALID_ASSOCIATION_TARGET for the chain; got %d: %v", n, res)
	}
	if _, ok := issueWith(res, diag.E_INVALID_ASSOCIATION_TARGET, `"Line"`); !ok {
		t.Errorf("the one diagnostic should sit on the first part type that inherits it; got %v", res)
	}
}

func TestCollisions_ReportedOnceAtTheDeclaration(t *testing.T) {
	t.Parallel()

	const src = `schema "s"

abstract type Base {
    id String primary
    firstName String
}

type Child extends Base {
    firstname String
}

type Grand extends Child {
    extra Integer
}
`
	res := loadRules(t, src)
	if n := countCode(res, diag.E_CASE_COLLISION); n != 1 {
		t.Fatalf("want one E_CASE_COLLISION; got %d: %v", n, res)
	}
	is, _ := issueWith(res, diag.E_CASE_COLLISION, "firstname")
	line := strings.Split(src, "\n")[is.Span().Start.Line-1]
	if !strings.Contains(line, "firstname String") {
		t.Errorf("the diagnostic anchors at %q, want the child's declaration", strings.TrimSpace(line))
	}
}

func TestCollisions_TwoInheritedMembersReportedOnTheCombiningType(t *testing.T) {
	t.Parallel()

	const src = `schema "s"

abstract type A {
    id String primary
    firstName String
}

abstract type B {
    id String primary
    firstname String
}

type T extends A, B {
    extra Integer
}
`
	res := loadRules(t, src)
	if n := countCode(res, diag.E_CASE_COLLISION); n != 1 {
		t.Fatalf("want one E_CASE_COLLISION; got %d: %v", n, res)
	}
	is, _ := issueWith(res, diag.E_CASE_COLLISION, "firstName")
	line := strings.Split(src, "\n")[is.Span().Start.Line-1]
	if !strings.Contains(line, "type T extends") {
		t.Errorf("the diagnostic anchors at %q, want the combining type", strings.TrimSpace(line))
	}
}

// The chain puts an abstract type between two part types, where asking only the direct supertypes would draw
// the refusal twice. The chain is itself refused (E_INVALID_SUPERTYPE).
func TestPartType_InheritedAssociationReportedOncePerChain(t *testing.T) {
	t.Parallel()
	const src = `schema "s"

type Owner {
	id String primary
}

abstract type HasOwner {
	--> OWNED_BY (one) Owner
}

part type P0 extends HasOwner {
	id String primary
}

abstract type Mid extends P0 {
	m String
}

part type P1 extends Mid {
	pid String primary
}
`
	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), src, "s.yammm", schema.WithWarnings(warn))
	})
	var reported []string
	for is := range res.Issues() {
		if strings.Contains(is.Message(), "cannot carry an association") {
			reported = append(reported, is.Message())
		}
	}
	if len(reported) != 1 {
		t.Fatalf("the refusal was reported %d times, want 1: %v", len(reported), reported)
	}
	if n := codeCounts(res)[diag.E_INVALID_SUPERTYPE]; n != 1 {
		t.Errorf("want one E_INVALID_SUPERTYPE for Mid extends P0, got %d: %v", n, res)
	}
	if !strings.Contains(reported[0], `"P0"`) {
		t.Errorf("reported on %q; want the first part type in the chain, P0", reported[0])
	}
}
