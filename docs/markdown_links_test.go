package docs_test

import (
	"testing"

	"github.com/simon-lentz/yammm/internal/doclint"
)

func TestModuleMarkdownLinksResolve(t *testing.T) {
	t.Parallel()
	checked := doclint.AssertMarkdownLinksResolve(t, "..")
	// A shrunken walk would pass.
	if checked < 35 {
		t.Errorf("resolved only %d links; the walk is not reaching the Markdown", checked)
	}
	t.Logf("resolved %d links", checked)
}
