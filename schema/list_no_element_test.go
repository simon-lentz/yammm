package schema_test

import (
	"testing"

	"github.com/simon-lentz/yammm/schema"
)

// CheckConstraint refuses such a List, and its methods must still not panic.
func TestListConstraint_WithNoElementAnswersEveryMethod(t *testing.T) {
	t.Parallel()
	for name, build := range map[string]func() schema.ListConstraint{
		"the zero value":      func() schema.ListConstraint { return schema.ListConstraint{} },
		"a nil element":       func() schema.ListConstraint { return schema.TestNewListConstraint(nil) },
		"bounded, no element": func() schema.ListConstraint { return schema.TestListLenBetween(nil, 1, 3) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			list, twin := build(), build()
			ref := schema.TestNewAliasConstraint("A", list)
			if got := list.String(); got != "List<>" && got != "List<>[1, 3]" {
				t.Errorf("String = %q", got)
			}
			if !schema.TestConstraintEqual(list, twin) || !schema.TestConstraintEqual(ref, twin) {
				t.Error("a List with no element is not equal to itself")
			}
			if schema.TestConstraintEqual(list, schema.TestNewListConstraint(schema.TestNewStringConstraint())) || schema.TestConstraintEqual(schema.TestNewListConstraint(schema.TestNewStringConstraint()), list) {
				t.Error("a List with no element equals a List of String")
			}
			if schema.TestConstraintNarrowsTo(list, twin) || schema.TestConstraintNarrowsTo(ref, twin) {
				t.Error("a List with no element narrows")
			}
			if schema.TestConstraintIsResolved(list) || schema.TestConstraintIsResolved(ref) {
				t.Error("a List with no element is resolved")
			}
		})
	}
}
