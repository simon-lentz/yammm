package neo4j

import (
	"testing"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

func TestDiff_PanicsOnAZeroSchema(t *testing.T) {
	t.Parallel()
	got := yammmtest.AssertPanics(t, func() { _, _ = Diff(cypher.Config{}, schema.Schema{}, nil, nil, nil) })
	if got != "neo4j.Diff: zero Schema" {
		t.Errorf("panicked with %v, want %q", got, "neo4j.Diff: zero Schema")
	}
}
