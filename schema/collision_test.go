package schema_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/diag"
)

func TestLoad_APropertyCollidesWithTheFieldOfARelationOfEitherKind(t *testing.T) {
	t.Parallel()
	const part = "part type K {\n\tk String primary\n}\n"
	for _, relation := range []string{"--> ITEMS (many) T", "*-> ITEMS (many) K"} {
		res := issuesOf(t, part+"type T {\n\tid String primary\n\titems String\n\t"+relation+"\n}\n")
		wantCounts(t, res, map[diag.Code]int{diag.E_PROPERTY_RELATION_COLLISION: 1})
	}
	res := issuesOf(t, part+"type T {\n\tid String primary\n\titem String\n\t*-> ITEMS (many) K\n}\n")
	assert.Empty(t, issueLines(res))
}
