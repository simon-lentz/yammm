package snapshot

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/schema"
)

// Every keyed instance runs this check.
func TestWireComponentAgrees_DecidesAStringIntOrBoolPairWithoutAllocating(t *testing.T) {
	str, integer, boolean := schematest.Constraint(t, "String"), schematest.Constraint(t, "Integer"), schematest.Constraint(t, "Boolean")
	for _, c := range []struct {
		name      string
		x, y      any
		c         schema.Constraint
		wantAgree bool
	}{
		{"one string", "a", "a", str, true},
		{"two strings", "a", "b", str, false},
		{"one integer", json.Number("7"), json.Number("7"), integer, true},
		{"two integers", json.Number("7"), json.Number("8"), integer, false},
		{"one bool", true, true, boolean, true},
		{"two bools", true, false, boolean, false},
	} {
		assert.Equal(t, c.wantAgree, wireComponentAgrees(c.x, c.y, c.c), c.name)
		assert.Zero(t, testing.AllocsPerRun(100, func() { wireComponentAgrees(c.x, c.y, c.c) }), "%s: allocations", c.name)
	}
}
