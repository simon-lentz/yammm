package docs_test

import (
	"testing"

	"github.com/simon-lentz/yammm/internal/doclint"
	"github.com/simon-lentz/yammm/internal/raceskip"
)

// TestModuleCommentsStayShort holds every comment of the module to its limit.
func TestModuleCommentsStayShort(t *testing.T) {
	t.Parallel()
	// The module is read on one goroutine, and the detector multiplies each read.
	raceskip.Skip(t)
	checked := doclint.AssertCommentLengths(t, "..")
	// The floor sits just under the count at the tree that set it, so a walk
	// that stops reaching the source fails.
	if checked < 8300 {
		t.Errorf("read only %d comments across the module; the walk is not reaching the source", checked)
	}
	t.Logf("read %d comments", checked)
}
