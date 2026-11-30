package typekind_test

import (
	"testing"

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
			if got := typekind.Extends(sub, super); got != allowed[[2]typekind.Kind{sub, super}] {
				t.Errorf("Extends(%d, %d) = %v", sub, super, got)
			}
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
		if got := typekind.Targets(row.rel, row.target); got != row.want {
			t.Errorf("Targets(%d, %d) = %v, want %v", row.rel, row.target, got, row.want)
		}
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
		if got := typekind.Holds(row.holder, row.rel); got != row.want {
			t.Errorf("Holds(%d, %d) = %v, want %v", row.holder, row.rel, got, row.want)
		}
	}
	for _, row := range []struct {
		abstract, part bool
		want           typekind.Kind
	}{{false, false, typekind.Concrete}, {true, false, typekind.Abstract}, {false, true, typekind.Part}} {
		if got := typekind.Of(row.abstract, row.part); got != row.want {
			t.Errorf("Of(%v, %v) = %d, want %d", row.abstract, row.part, got, row.want)
		}
	}
}
