package schema

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/annotation"
)

// The editor would offer a catalogued annotation with no validator, and the loader would refuse it.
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
