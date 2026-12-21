package docs_test

import (
	"testing"

	"github.com/simon-lentz/yammm/internal/doclint"
	"github.com/simon-lentz/yammm/internal/raceskip"
)

func TestModuleNamesCarryNoProcessReference(t *testing.T) {
	t.Parallel()
	raceskip.Skip(t)
	paths, tests := doclint.AssertProcessFreeNames(t, "..")
	// A shrunken walk would pass.
	if paths < 1000 {
		t.Errorf("read only %d paths; the walk is not reaching the tracked tree", paths)
	}
	if tests < 1500 {
		t.Errorf("read only %d test functions; the walk is not reaching the test files", tests)
	}
	t.Logf("read %d paths and %d test functions", paths, tests)
}
