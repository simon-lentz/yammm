package docs_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/doclint"
	"github.com/simon-lentz/yammm/internal/raceskip"
)

func TestModuleQualifiedNamesExist(t *testing.T) {
	t.Parallel()
	raceskip.Skip(t)
	n := doclint.AssertQualifiedNamesExist(t, "..")
	// A shrunken walk would pass.
	assert.GreaterOrEqual(t, n.Markdown, 100, "the walk is not reaching the Markdown")
	assert.GreaterOrEqual(t, n.Comments, 250, "the walk is not reaching the comments")
	t.Logf("resolved %d names of the Markdown and %d of the comments", n.Markdown, n.Comments)
}
