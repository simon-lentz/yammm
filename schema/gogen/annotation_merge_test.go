package gogen_test

import (
	"context"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/gogen"
)

// mergedAnnotationSchema declares one datatype-typed property on two abstract ancestors, one of them
// annotated. The child's merged property is a synthesized copy that appears in no type's own property slice.
const mergedAnnotationSchema = `schema "probe"
type Money = Float[0.0, _]
abstract type A {
	id String primary
	amount Money
}
abstract type B {
	id String primary
	amount Money @writeOnce
}
type C extends A, B {}
`

// The datatype table is keyed by the declared property and read through [schema.Property.Origin]. A lookup by
// the merged copy finds nothing, and Marshal fails on a schema that loads clean.
func TestMarshal_MergedAnnotationProperty(t *testing.T) {
	s, loadErr := schema.LoadString(context.Background(), mergedAnnotationSchema, "probe.yammm")
	if loadErr != nil {
		t.Fatalf("load: %v", loadErr)
	}

	got, err := gogen.Marshal(s)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if !strings.Contains(string(got), "Amount *Money") {
		t.Errorf("generated C should carry the named Money field; got:\n%s", got)
	}
}

// mergedListAnnotationSchema is mergedAnnotationSchema with a List<DataType> property.
const mergedListAnnotationSchema = `schema "probe"
type Code = String
abstract type A {
	id String primary
	tags List<Code>
}
abstract type B {
	id String primary
	tags List<Code> @writeOnce
}
type C extends A, B {}
`

// A lookup by the merged copy emits []Code on the ancestors and []string on the child, which do not assign to
// each other.
func TestMarshal_MergedAnnotationListProperty(t *testing.T) {
	s, loadErr := schema.LoadString(context.Background(), mergedListAnnotationSchema, "probe.yammm")
	if loadErr != nil {
		t.Fatalf("load: %v", loadErr)
	}

	got, err := gogen.Marshal(s)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if n := strings.Count(string(got), "Tags []Code"); n != 3 {
		t.Errorf("every type declaring tags should emit []Code; got %d of 3 in:\n%s", n, got)
	}
	if strings.Contains(string(got), "Tags []string") {
		t.Errorf("the merged property must not degrade to the primitive element type; got:\n%s", got)
	}
}
