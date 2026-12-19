package graph_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/graph"
)

// The text of the zero value, or of one out of range, is no wire text.
func TestUnresolvedReason_TheZeroNamesNoReason(t *testing.T) {
	t.Parallel()
	assert.Equal(t, graph.ReasonTargetMissing, graph.UnresolvedReason(1))
	for _, r := range []graph.UnresolvedReason{0, graph.ReasonEmpty + 1} {
		assert.Equal(t, fmt.Sprintf("UnresolvedReason(%d)", uint8(r)), r.String())
	}
}
