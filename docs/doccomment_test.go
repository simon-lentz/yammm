package docs_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/doclint"
	"github.com/simon-lentz/yammm/internal/raceskip"
)

func TestModuleDocCommentsRender(t *testing.T) {
	t.Parallel()
	raceskip.Skip(t)
	checked := doclint.AssertDocCommentsRender(t, "..")
	// A shrunken walk would pass.
	assert.GreaterOrEqual(t, checked, 2000, "the walk is not reaching the source")
	t.Logf("read %d doc comments", checked)
}
