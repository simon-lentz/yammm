package docs_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/doclint"
	"github.com/simon-lentz/yammm/internal/raceskip"
)

func TestModuleNamesCarryNoProcessReference(t *testing.T) {
	t.Parallel()
	raceskip.Skip(t)
	paths, tests := doclint.AssertProcessFreeNames(t, "..")
	// A shrunken walk would pass.
	assert.GreaterOrEqual(t, paths, 1000, "the walk is not reaching the tracked tree")
	assert.GreaterOrEqual(t, tests, 1500, "the walk is not reaching the test files")
	t.Logf("read %d paths and %d test functions", paths, tests)
}
