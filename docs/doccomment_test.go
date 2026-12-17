package docs_test

import (
	"testing"

	"github.com/simon-lentz/yammm/internal/doclint"
	"github.com/simon-lentz/yammm/internal/raceskip"
)

func TestModuleDocCommentsRender(t *testing.T) {
	t.Parallel()
	raceskip.Skip(t)
	checked := doclint.AssertDocCommentsRender(t, "..")
	// A shrunken walk would pass.
	if checked < 2000 {
		t.Errorf("read only %d doc comments across the module; the walk is not reaching the source", checked)
	}
	t.Logf("read %d doc comments", checked)
}
