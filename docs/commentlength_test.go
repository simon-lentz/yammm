package docs_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/doclint"
	"github.com/simon-lentz/yammm/internal/raceskip"
)

func TestModuleCommentsStayShort(t *testing.T) {
	t.Parallel()
	// The module is read on one goroutine, and the detector multiplies each read.
	raceskip.Skip(t)
	checked := doclint.AssertCommentLengths(t, "..")
	// A shrunken walk would pass.
	assert.GreaterOrEqual(t, checked, 5000, "the walk is not reaching the source")
	t.Logf("read %d comments", checked)
}
