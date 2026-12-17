package schema

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/location"
)

func TestLoad_SealsItsTypesAndRelations(t *testing.T) {
	t.Parallel()
	s, err := LoadString(t.Context(), "schema \"s\"\ntype T {\n\tid String primary\n\t--> R (one) T\n\t*-> C (one) K\n}\npart type K {\n\tid String primary\n}\n", "s.yammm")
	require.NoError(t, err)
	ty, ok := s.Type("T")
	require.True(t, ok)
	assoc, ok := ty.Relation("R")
	require.True(t, ok)
	comp, ok := ty.Relation("C")
	require.True(t, ok)
	for name, mutate := range map[string]func(){
		"a second seal":                ty.seal,
		"setNameSpan":                  func() { ty.setNameSpan(location.Span{}) },
		"setSchemaName":                func() { ty.setSchemaName("") },
		"setProperties":                func() { ty.setProperties(nil) },
		"setAssociations":              func() { ty.setAssociations(nil) },
		"setCompositions":              func() { ty.setCompositions(nil) },
		"setInvariants":                func() { ty.setInvariants(nil) },
		"setAllInvariants":             func() { ty.setAllInvariants(nil) },
		"setAnnotations":               func() { ty.setAnnotations(nil) },
		"setAllAnnotations":            func() { ty.setAllAnnotations(nil) },
		"setInherits":                  func() { ty.setInherits(nil) },
		"setSuppressedAnnotations":     func() { ty.setSuppressedAnnotations(nil) },
		"setAllProperties":             func() { ty.setAllProperties(nil) },
		"setPrimaryKeys":               func() { ty.setPrimaryKeys(nil) },
		"setAllAssociations":           func() { ty.setAllAssociations(nil) },
		"setAllCompositions":           func() { ty.setAllCompositions(nil) },
		"setSuperTypes":                func() { ty.setSuperTypes(nil) },
		"setSubTypes":                  func() { ty.setSubTypes(nil) },
		"an association's second seal": assoc.seal,
		"an association's setTargetID": func() { assoc.setTargetID(TypeID{}) },
		"a composition's second seal":  comp.seal,
		"a composition's setTargetID":  func() { comp.setTargetID(TypeID{}) },
	} {
		assert.Panics(t, mutate, name)
	}
}
