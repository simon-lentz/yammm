package neo4j

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

func TestDiff_PanicsOnAZeroSchema(t *testing.T) {
	t.Parallel()
	assert.PanicsWithValue(t, "neo4j.Diff: zero Schema", func() {
		_, _ = Diff(cypher.Config{}, schema.Schema{}, nil, nil, nil)
	})
}
