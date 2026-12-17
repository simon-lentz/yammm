// The Windows clock behind process times ticks too coarsely for these runs.

//go:build unix

package markdown

import (
	"strings"
	"testing"
	"time"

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
		ratio := yammmtest.CostRatio(t, 8000, func(n int) time.Duration {
			s := loadSources(t, schemaWithDocs(map[string]string{tt.position: strings.Repeat(tt.line, n)}))
			start := yammmtest.CPUTime(t)
			if _, err := Marshal(s); err != nil {
				t.Fatal(err)
			}
			return yammmtest.CPUTime(t) - start
		})
		if ratio >= maxLinearRatio {
			t.Errorf("%s: eight times the lines cost %.0f times the time, want under %d", tt.name, ratio, maxLinearRatio)
		}
	}
}
