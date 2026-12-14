package docs_test

import (
	"testing"

	"github.com/simon-lentz/yammm/internal/doclint"
)

func TestModuleDocLinks(t *testing.T) {
	t.Parallel()
	checked := doclint.AssertNoDanglingLinks(t, "..")
	// A shrunken walk would pass.
	if checked < 500 {
		t.Errorf("resolved only %d doc links across the module; the walk is not reaching the source", checked)
	}
	t.Logf("resolved %d doc links", checked)
}
