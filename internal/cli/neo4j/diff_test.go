package neo4j_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
)

// The driver reads an empty database name as the user's home database.
func TestDiff_RefusesAnEmptyDatabase(t *testing.T) {
	t.Parallel()
	r := clitest.Run(t, "neo4j", "diff", "--uri", "bolt://"+unreachable, "--database", "", validSchema)
	assert.Equal(t, cli.ExitUsage, r.Code)
	assert.Equal(t, "error: invalid --database \"\": the name is empty\n", r.Stderr)
}

func TestDiff_RefusesASchemaItCannotLabelBeforeItConnects(t *testing.T) {
	t.Parallel()
	path := clitest.WriteFile(t, "a.yammm", "schema \"a__B\"\n\ntype C {\n\tid String primary\n}\n")
	r := clitest.Run(t, "neo4j", "diff", "--uri", "bolt://"+unreachable, path)
	assert.Equal(t, cli.ExitValidation, r.Code)
	assert.Equal(t, 1, strings.Count(r.Stderr, "E_NEO4J_INVALID_IDENTIFIER"), r.Stderr)
	assert.NotContains(t, r.Stderr, "verify neo4j connectivity")
}

func TestDiff_ReportsTheGenerationWarningsWhenTheConnectionFails(t *testing.T) {
	t.Parallel()
	r := clitest.Run(t, "neo4j", "diff", "--uri", "neo4j://"+unreachable, "--edition", "community", "--separator", "__", validSchema)
	assert.Equal(t, cli.ExitRuntime, r.Code)
	assert.Equal(t, 1, strings.Count(r.Stderr, "W_NEO4J_EDITION_CONSTRAINT_OMITTED"), r.Stderr)
	assert.Contains(t, r.Stderr, "verify neo4j connectivity")
}
