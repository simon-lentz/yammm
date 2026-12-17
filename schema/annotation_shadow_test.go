package schema_test

import (
	"testing"

	"github.com/simon-lentz/yammm/diag"
)

func TestAnnotation_Shadow_IdenticalRedeclarationDropsAndWarns(t *testing.T) {
	t.Parallel()
	s, res := loadNoErr(t, `schema "main"
type Base {
	id String primary
	first_seen Timestamp @writeOnce
}
type Derived extends Base {
	first_seen Timestamp
}`)
	if _, ok := typeProperty(t, schemaType(t, s, "Derived"), "first_seen").Annotation("writeOnce"); ok {
		t.Error("Derived.first_seen should not carry the dropped inherited @writeOnce")
	}
	if n := codeCounts(res)[diag.W_ANNOTATION_SHADOWED]; n != 1 {
		t.Errorf("want exactly 1 W_ANNOTATION_SHADOWED, got %d: %v", n, res)
	}
}

func TestAnnotation_Shadow_NarrowingRedeclarationDropsAndWarns(t *testing.T) {
	t.Parallel()
	_, res := loadNoErr(t, `schema "main"
type Base {
	id String primary
	state String @index
}
type Derived extends Base {
	state String required
}`)
	if n := codeCounts(res)[diag.W_ANNOTATION_SHADOWED]; n != 1 {
		t.Errorf("want exactly 1 W_ANNOTATION_SHADOWED, got %d: %v", n, res)
	}
}

func TestAnnotation_Shadow_RestatedAnnotationNoWarning(t *testing.T) {
	t.Parallel()
	s, res := loadNoErr(t, `schema "main"
type Base {
	id String primary
	first_seen Timestamp @writeOnce
}
type Derived extends Base {
	first_seen Timestamp @writeOnce
}`)
	if _, ok := typeProperty(t, schemaType(t, s, "Derived"), "first_seen").Annotation("writeOnce"); !ok {
		t.Error("Derived.first_seen should keep the re-stated @writeOnce")
	}
	if n := codeCounts(res)[diag.W_ANNOTATION_SHADOWED]; n != 0 {
		t.Errorf("want no W_ANNOTATION_SHADOWED, got %d: %v", n, res)
	}
}

func TestAnnotation_Shadow_DiamondEqualAncestorsSilent(t *testing.T) {
	t.Parallel()
	s, res := loadNoErr(t, `schema "main"
abstract type A {
	id String primary
	x String @index
}
abstract type B {
	x String
}
type C extends A, B {
	extra String
}`)
	if _, ok := typeProperty(t, schemaType(t, s, "C"), "x").Annotation("index"); !ok {
		t.Error("C.x should keep A's @index (first-linearized ancestor survives)")
	}
	if n := codeCounts(res)[diag.W_ANNOTATION_SHADOWED]; n != 0 {
		t.Errorf("diamond dedup must be silent, got %d W_ANNOTATION_SHADOWED: %v", n, res)
	}
}

func TestAnnotation_Shadow_MultiAncestorTwoWarnings(t *testing.T) {
	t.Parallel()
	_, res := loadNoErr(t, `schema "main"
abstract type A {
	id String primary
	x String @index
}
abstract type B {
	x String @writeOnce
}
type C extends A, B {
	x String
}`)
	if n := codeCounts(res)[diag.W_ANNOTATION_SHADOWED]; n != 2 {
		t.Errorf("want 2 W_ANNOTATION_SHADOWED (one per shadowed ancestor), got %d: %v", n, res)
	}
}

func TestAnnotation_Shadow_WarningLocatesBothDeclarations(t *testing.T) {
	t.Parallel()
	_, res := loadNoErr(t, `schema "main"
type Base {
	id String primary
	state String @index
}
type Derived extends Base {
	state String required
}`)
	for issue := range res.Issues() {
		if issue.Code() != diag.W_ANNOTATION_SHADOWED {
			continue
		}
		if line := issue.Span().Start.Line; line != 7 {
			t.Errorf("span starts at line %d, want the re-declaration on line 7", line)
		}
		related := issue.Related()
		if len(related) != 1 || related[0].Span.Start.Line != 4 || related[0].Message != "inherited annotation declared here" {
			t.Errorf("related = %v, want the inherited @index on line 4", related)
		}
		return
	}
	t.Errorf("no W_ANNOTATION_SHADOWED: %v", res)
}
