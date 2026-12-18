package docs_test

import (
	"testing"

	"github.com/simon-lentz/yammm/internal/doclint"
	"github.com/simon-lentz/yammm/internal/raceskip"
)

func TestModuleQualifiedNamesExist(t *testing.T) {
	t.Parallel()
	raceskip.Skip(t)
	n := doclint.AssertQualifiedNamesExist(t, "..")
	// A shrunken walk would pass.
	if n.Markdown < 100 || n.Comments < 250 {
		t.Errorf("resolved only %d names of the Markdown and %d of the comments; the walk is not reaching them", n.Markdown, n.Comments)
	}
	t.Logf("resolved %d names of the Markdown and %d of the comments", n.Markdown, n.Comments)
}
