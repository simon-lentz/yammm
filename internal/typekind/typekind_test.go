package typekind_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/typekind"
)

func TestExtends_ASupertypeIsAbstractOrOfTheSubtypesKind(t *testing.T) {
	t.Parallel()
	kinds := []typekind.Kind{typekind.Concrete, typekind.Abstract, typekind.Part}
	allowed := map[[2]typekind.Kind]bool{
		{typekind.Concrete, typekind.Concrete}: true,
		{typekind.Concrete, typekind.Abstract}: true,
		{typekind.Part, typekind.Part}:         true,
		{typekind.Part, typekind.Abstract}:     true,
		{typekind.Abstract, typekind.Abstract}: true,
	}
	for _, sub := range kinds {
		for _, super := range kinds {
			assert.Equal(t, allowed[[2]typekind.Kind{sub, super}], typekind.Extends(sub, super), "Extends(%d, %d)", sub, super)
		}
	}
}

func TestTargetsAndHolds_ReadTheRelationRules(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		rel    typekind.Relation
		target typekind.Kind
		want   bool
	}{
		{typekind.Association, typekind.Concrete, true},
		{typekind.Association, typekind.Abstract, false},
		{typekind.Association, typekind.Part, false},
		{typekind.Composition, typekind.Part, true},
		{typekind.Composition, typekind.Concrete, false},
		{typekind.Composition, typekind.Abstract, false},
		{0, typekind.Concrete, false},
	} {
		assert.Equal(t, row.want, typekind.Targets(row.rel, row.target), "Targets(%d, %d)", row.rel, row.target)
	}
	for _, row := range []struct {
		holder typekind.Kind
		rel    typekind.Relation
		want   bool
	}{
		{typekind.Part, typekind.Association, false},
		{typekind.Part, typekind.Composition, true},
		{typekind.Concrete, typekind.Association, true},
		{typekind.Abstract, typekind.Association, true},
	} {
		assert.Equal(t, row.want, typekind.Holds(row.holder, row.rel), "Holds(%d, %d)", row.holder, row.rel)
	}
	for _, row := range []struct {
		abstract, part bool
		want           typekind.Kind
	}{{false, false, typekind.Concrete}, {true, false, typekind.Abstract}, {false, true, typekind.Part}} {
		assert.Equal(t, row.want, typekind.Of(row.abstract, row.part), "Of(%v, %v)", row.abstract, row.part)
	}
}
