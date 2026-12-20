package neo4j_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
)

func TestDiff_ReadsTheURIFromItsVariable(t *testing.T) {
	t.Setenv("YAMMM_NEO4J_URI", "neo4j://"+unreachable)
	r := clitest.Run(t, "neo4j", "diff", validSchema)
	assert.Equal(t, cli.ExitRuntime, r.Code)
	assert.Contains(t, r.Stderr, `verify neo4j connectivity at "neo4j://127.0.0.1:1"`)
}

func TestDiff_ReadsAnEmptyVariableAsUnset(t *testing.T) {
	t.Setenv("YAMMM_NEO4J_URI", "")
	// A load of this schema writes a warning.
	r := clitest.Run(t, "neo4j", "diff", "../testdata/annotation_shadowed.yammm")
	assert.Equal(t, cli.ExitUsage, r.Code)
	assert.Equal(t, "error: --uri is required (or set YAMMM_NEO4J_URI)\n", r.Stderr)
	assert.Empty(t, r.Stdout)

	t.Setenv("YAMMM_NEO4J_DATABASE", "")
	r = clitest.Run(t, "neo4j", "diff", "--uri", "bolt://"+unreachable, validSchema)
	assert.Equal(t, cli.ExitRuntime, r.Code, "%s", r.Stderr)
}
