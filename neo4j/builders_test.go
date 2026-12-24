package neo4j_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/neo4j"
)

// A caller runs its own statement over a query's rows, and reads the count, under these names.
func TestRowNames(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "from_", neo4j.RelFromRowPrefix)
	assert.Equal(t, "to_", neo4j.RelToRowPrefix)
	assert.Equal(t, "matched_rows", neo4j.MatchedRowsColumn)
}
