// The Windows clock behind process times ticks too coarsely for these runs.

//go:build unix

package markdown

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// maxLinearRatio separates eight times the lines at linear cost, 5 to 11, from a mapping quadratic in a cell's
// lines, 30 to 52.
const maxLinearRatio = 32

// A long doc comment costs time linear in its lines, in a cell and in a block.
func TestMarshal_ALongDocCommentCostsLinearTime(t *testing.T) {
	raceskip.Skip(t)
	for _, tt := range []struct {
		name, position, line string
	}{
		{"a cell", "property", "a `b` c <br> [A] $d$\n"},
		{"a cell of list items", "property", "  - a [A] | b\n"},
		{"a block", "type", "Some <b>bold</b> text, [A] and `<i>` code.\n"},
	} {
		ratio := yammmtest.CostRatio(t, maxLinearRatio, 8000, func(n int) time.Duration {
			s := loadSources(t, schemaWithDocs(map[string]string{tt.position: strings.Repeat(tt.line, n)}))
			start := yammmtest.CPUTime(t)
			_, err := Marshal(s)
			require.NoError(t, err)
			return yammmtest.CPUTime(t) - start
		})
		assert.Less(t, ratio, float64(maxLinearRatio), "%s: the cost of eight times the lines against the cost of the lines", tt.name)
	}
}
