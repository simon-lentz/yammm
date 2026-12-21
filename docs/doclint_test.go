package docs_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/doclint"
)

func TestModuleDocLinks(t *testing.T) {
	t.Parallel()
	checked := doclint.AssertNoDanglingLinks(t, "..")
	// A shrunken walk would pass.
	assert.GreaterOrEqual(t, checked, 500, "the walk is not reaching the source")
	t.Logf("resolved %d doc links", checked)
}
