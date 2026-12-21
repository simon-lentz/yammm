package docs_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/doclint"
)

func TestModuleMarkdownLinksResolve(t *testing.T) {
	t.Parallel()
	checked := doclint.AssertMarkdownLinksResolve(t, "..")
	// A shrunken walk would pass.
	assert.GreaterOrEqual(t, checked, 35, "the walk is not reaching the Markdown")
	t.Logf("resolved %d links", checked)
}
