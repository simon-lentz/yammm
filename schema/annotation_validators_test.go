package schema

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/annotation"
)

// TestAnnotationValidators_CoverTheCatalogue holds the validators' keys equal
// to the catalogue's: a catalogued annotation with no validator would be
// offered by the editor and refused by the loader, and a validator with no
// entry would be accepted and never offered.
func TestAnnotationValidators_CoverTheCatalogue(t *testing.T) {
	t.Parallel()

	var catalogued []annotation.Key
	for s := range annotation.All() {
		catalogued = append(catalogued, s.Key)
	}
	validated := slices.Collect(maps.Keys(annotationValidators))
	order := func(a, b annotation.Key) int {
		return cmp.Or(cmp.Compare(a.Placement, b.Placement), strings.Compare(a.Name, b.Name))
	}
	slices.SortFunc(catalogued, order)
	slices.SortFunc(validated, order)
	if !slices.Equal(catalogued, validated) {
		t.Errorf("validators %v, catalogue %v", validated, catalogued)
	}
}
